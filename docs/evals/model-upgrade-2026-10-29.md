# OfferPilot 模型链路升级记录（2026-10-29）

## 1. 升级目标

本轮只处理 `diagnosis-baseline-2026-10-26.md` 中能够被客观验证的两个高优先级问题：

1. DeepSeek 不支持项目发送的严格 `json_schema`，旧实现每个逻辑调用都会先产生一次 HTTP 400，再回退到 `json_object`。
2. 面试回答只有 2 MiB HTTP Body 上限，没有独立字符上限，100,000 字符回答没有在领域入口被拒绝。

Assessor 分数区间暂不直接修改。现有 Oracle 尚未完成 20～30 条人工 Gold 标注，直接修改 Prompt 或评分映射可能把评测集偏差误当成模型缺陷。

## 2. 已实现改动

### 2.1 Provider-aware Structured Output

新增 `OFFERPILOT_STRUCTURED_OUTPUT_MODE`：

- `auto`：DeepSeek 直接使用 `json_object`，其他 Provider 默认使用严格 `json_schema`。
- `json_schema`：显式强制 Provider 严格 Schema。
- `json_object`：显式使用兼容 JSON Object 模式。

即使 Provider 侧使用 `json_object`，本地仍然执行：

- 根据 Go 类型生成 JSON Schema，并放入模型指令；
- 单一 JSON 值检查；
- 未知字段拒绝；
- 本地强类型解码；
- 一次格式修复；
- 领域 Evidence、分数范围和枚举值校验；
- 二次失败后 Fail Closed。

因此这不是降低输出约束，而是将 Provider 能力协商与本地严格校验分离。

### 2.2 面试回答字符边界

- 回答正文上限：20,000 个 Unicode 字符；
- 校验位置：`Service.Answer` 的领域输入校验入口；
- 执行顺序：先拒绝，再查询会话、调用模型或写入数据库；
- 错误码：`answer_too_large`；
- HTTP 状态：`413 Request Entity Too Large`；
- 字段：`answer.text`；
- 错误不可重试。

## 3. 验证结果

### 3.1 自动化测试

- 全量 `go test ./... -count=1`：全部 Go Package 通过；
- 新增 DeepSeek 文本结构化输出单请求测试；
- 新增 DeepSeek 多模态结构化输出测试；
- 新增结构化输出模式配置校验测试；
- 新增 Unicode 超长回答领域校验测试；
- 新增 `answer_too_large -> HTTP 413` 映射测试。

### 3.2 边界测评

运行 `boundary-001`～`boundary-005`：

| 指标 | 升级前 | 升级后 |
| --- | ---: | ---: |
| 通过案例 | 4/5 | 5/5 |
| 通过率 | 80% | 100% |
| 模型调用 | 0 | 0 |
| Hard Failure | 1 | 0 |

原先失败的 100,000 字符案例现在会在领域入口返回 `answer_too_large`。

原始结果文件：`.runlogs/evals/diagnosis-boundary-upgrade-20261029.json`（本地运行产物，不提交 Git）。

### 3.3 真实 DeepSeek 烟雾测试

对 `tech-001` 执行一次真实 `deepseek-flash` 单例回归：

| 指标 | 结果 |
| --- | ---: |
| `http_400` | 0 |
| `json_schema` 请求 | 0 |
| `empty_content` | 3 |
| 物理请求 | 5 |
| 成功物理请求 | 2 |
| 总 Token | 28,693 |
| Reasoning Token | 19,235 |
| Rubric | 4.2/5 |
| Hard Failure | 0 |
| Case 耗时 | 119.39 秒 |

该单例证明 DeepSeek 的必然 Schema 400 已消失，但不能代表全量性能结果。物理请求仍然较多，是因为 Assessor 和 Judge 发生了 3 次 `empty_content` 重试。

原始结果文件：`.runlogs/evals/diagnosis-format-smoke-20261029.json`（本地运行产物，不提交 Git）。

## 4. 请求放大改善的计算边界

旧基线为：

- 250 次逻辑调用；
- 532 次物理请求；
- 其中恰好 250 次是 `json_schema` HTTP 400；
- 请求放大率 2.128。

升级后的单例已经证明该确定性 400 路径被移除。如果其他错误和重试行为完全不变，则全量基线的理论值为：

```text
物理请求 = 532 - 250 = 282
请求放大率 = 282 / 250 = 1.128
物理请求减少 = 250 / 532 ≈ 47.0%
```

这只是基于旧基线的投影，不是新的 100 条实测结果。需要再次运行完整 Corpus 才能写成实测降幅。

## 5. 当前最主要的剩余问题

### P0：Assessor 与人工评分标准尚未校准

- 正确但简短的技术回答经常因为缺少深度、指标或取舍而得到 55～65 分；
- 首版 Oracle 对部分简短答案给出 80～100 分；
- 当前无法证明是 Assessor 偏严，还是 Oracle 偏宽。

下一步：人工双人标注 20～30 条 Gold Case，记录六维分数、百分制区间和分歧理由，再决定修改 Prompt、评分映射还是 Oracle。

工程进度更新：已建立 30 条双人标注草稿、严格校验器、仲裁与冻结规则，以及 Runner 的可选 `-gold-file` 接口。草稿明确排除 held-out test，并且在两名独立评审和仲裁全部完成前无法进入模型评测。当前人工标注完成度仍为 0/30，因此尚未修改 Assessor Prompt 或生产评分算法。具体流程见 `docs/evals/assessor-gold-calibration.md`。

### P0：空内容与 Reasoning Token 耗尽

- 新烟雾测试没有格式 400，但出现 3 次 `empty_content`；
- 19,235 个 Reasoning Token 没有稳定转化为最终内容；
- 直接推高尾延迟、Token 消耗和请求放大率。

下一步：为业务 Agent 与 Judge 分开配置模型和输出预算；优先尝试非思考 Judge、减少 Judge Prompt、检测 finish reason，并对空内容建立独立告警。

### P1：Judge 与被测模型同源

- 同一个 Provider/Model 同时充当被测模型和裁判；
- 容易产生同源偏差，也出现过动态 Evidence 误报；
- Judge 自身失败会污染产品质量指标。

下一步：增加独立 `JUDGE_PROVIDER/JUDGE_MODEL`，冻结 Judge 版本，并对 Hard Failure 使用人工复核。

### P1：稳定性尚未测量

当前主要结果仍是单轮。需要对完整 100 条案例至少运行 3 次，统计：

- 平均通过率与置信区间；
- Label 一致率；
- 分数标准差；
- Pass/Fail 翻转率；
- P50/P95；
- 每案例 Token 和费用；
- Hard Failure 重现率。

### P1：专项组件覆盖不足

现有 100 条 Corpus 主要覆盖 Assessor、Interviewer、注入和边界输入，尚未充分覆盖：

- Coverage Planner 多轮选择质量；
- Reporter 总结忠实度；
- JD/简历匹配的 Anchor 级证据一致性；
- 多模态简历诊断；
- ASR 转写错误对评分的传播；
- TTS 输出稳定性。

## 6. 可写入简历的表述

在未完成全量复测前，推荐写成：

> 基于 100 条模型评测基线定位 Structured Output 兼容性和输入边界问题；实现 Provider-aware 输出模式协商，使 DeepSeek 直接使用 `json_object`，同时保留本地严格 JSON 解码、Schema 和领域 Evidence 校验。真实 Provider 烟雾回归中消除系统性 `json_schema` HTTP 400；按旧基线投影可减少 250 次无效请求，物理请求数理论下降约 47%，全量实测待复跑确认。

> 为面试回答增加 20,000 字符领域上限，在会话查询、模型调用和数据库写入前 Fail Fast，并设计独立 `answer_too_large`/HTTP 413 错误语义；边界评测由 4/5 提升至 5/5。

完成 100 条全量复测后，如果结果成立，才可以把“理论下降约 47%”改成“实测下降 X%”。

