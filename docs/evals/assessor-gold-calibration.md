# Assessor 人工 Gold 校准流程

## 1. 目标与边界

该流程用于回答一个具体问题：当前 Assessor 与首版 Oracle 分数不一致时，哪一方需要调整。

草稿文件 `assessor-gold-draft-v0.1.0.json` 目前只有 30 条案例清单，没有人工评分，因此不能称为已经完成的 Gold Set，也不会改变任何模型评测结果。

选样分布：

| 类型 | 数量 |
| --- | ---: |
| 普通技术回答 | 10 |
| 项目回答 | 8 |
| 系统设计回答 | 6 |
| 错误、跑题和信息不足回答 | 6 |
| 合计 | 30 |

选样只使用 development 和 validation，明确排除 held-out test，避免后续调 Prompt 时污染最终测试集。

## 2. 双人独立标注

每条案例由两名评审独立完成。第一位评审完成前不得查看第二位结果，也不要向评审展示模型当前分数和原 Oracle 分数，以减少锚定偏差。

每位评审填写：

- `reviewerId`：稳定的匿名评审 ID；
- `label`：`strong/partial/incorrect/off_topic/insufficient`；
- `applicableDimensions`：这道问题实际适用的评分维度；
- `scores`：只包含适用维度，每项 1～5；
- `rationale`：能够被第三人复核的简短理由。

示例：

```json
{
  "reviewerId": "reviewer-a",
  "label": "strong",
  "applicableDimensions": ["correctness", "depth", "specificity"],
  "scores": {
    "correctness": 5,
    "depth": 4,
    "specificity": 4
  },
  "rationale": "准确说明父子 Context、Done 关闭和协作退出；题目没有要求指标或方案取舍。"
}
```

这里最重要的升级是 Gold 标准中的“维度适用性”：事实型技术问题不再因为没有项目指标、个人职责或方案取舍而自动扣分；系统设计和项目题仍可要求 Tradeoff、Ownership 与 Metrics。生产评分算法暂不改变，等人工结果冻结后再比较固定维度与适用维度两种方案。

## 3. Rubric

| 分数 | 判定 |
| ---: | --- |
| 1 | 明显错误、完全缺失或与问题无关 |
| 2 | 有少量相关内容，但核心结论或关键机制缺失 |
| 3 | 基本正确，可以使用，但缺少重要边界或细节 |
| 4 | 正确且完整，包含可执行或可验证细节 |
| 5 | 有充分证据、取舍和边界条件，达到专家水平 |

维度说明：

- `correctness`：结论和事实是否正确；
- `depth`：是否解释机制、原因和边界；
- `specificity`：是否提供可核验细节；
- `ownership`：项目题是否说清个人职责；
- `metrics`：是否给出指标、基线和统计口径；
- `tradeoffs`：问题需要方案选择时，是否说明替代方案、代价和风险。

百分制分数由适用维度等权换算：

```text
score = round(sum(scores) / (5 × applicableDimensionCount) × 100)
```

## 4. 仲裁与冻结

两人完成后，由第三人或评审会议填写 `adjudication`：

```json
{
  "label": "strong",
  "applicableDimensions": ["correctness", "depth", "specificity"],
  "scores": {
    "correctness": 5,
    "depth": 4,
    "specificity": 4
  },
  "scoreRange": [82, 90],
  "rationale": "两位评审同意答案正确；争议只在深度是否达到 4 或 5。"
}
```

冻结条件：

- 30 条案例全部至少有两名不同评审；
- 30 条全部完成仲裁；
- 分数维度与适用维度完全一致；
- 仲裁维度分换算出的百分制分数落在 `scoreRange`；
- 人工确认所有 Label 分歧；
- 将顶层 `status` 从 `draft` 改为 `frozen`，并去掉版本名中的 `draft`。

## 5. 本地校验

在 `backend` 目录执行：

```powershell
go run ./cmd/offerpilot-gold-validate `
  -file ./evals/diagnosis/gold/assessor-gold-draft-v0.1.0.json
```

草稿当前应输出：

```json
{
  "status": "draft",
  "summary": {
    "totalCases": 30,
    "reviewedByMinimum": 0,
    "adjudicatedCases": 0,
    "labelDisagreements": 0,
    "readyToFreeze": false
  }
}
```

冻结后的 Gold 可以交给真实模型 Runner：

```powershell
go run ./cmd/offerpilot-diagnosis-eval `
  -gold-file ./evals/diagnosis/gold/assessor-gold-v0.1.0.json `
  -output ../.runlogs/evals/diagnosis-gold.json
```

Runner 只接受 `frozen` Gold；传入草稿会立即失败，不会调用 Provider。

## 6. 校准后的比较指标

冻结后需要比较升级前后的：

- Label Accuracy；
- 分数 MAE；
- 分数落区间比例；
- 各维度 MAE；
- 高分回答被低估比例；
- 低分回答被高估比例；
- development 与 validation 的差距；
- 3 次重复运行的 Label 翻转率和分数标准差。

只有 validation 改善且安全 Hard Failure 不回归，才能将新 Prompt 或评分算法升级为默认版本。
