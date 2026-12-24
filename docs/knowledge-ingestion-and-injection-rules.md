# 知识库清洗、去重、热度与注入规则 v1

状态：规则已确认；基础 Chunk 质量门禁已实现，知识候选归一化、跨来源去重和热度账本待按本文继续实现。

## 1. 核心原则

网页、面试题、知识点和学习材料不是同一个对象：

- **网页 Source**：原始来源及其抓取版本。
- **Chunk**：经过正文提取和分块的原始证据。
- **Knowledge Candidate**：从 Chunk 中抽取出的待归一化知识候选。
- **Knowledge Point**：经过分类、去重、证据补全和审核后可用于学习的规范知识点。
- **Question Signal**：面经中出现的题目，只证明某知识点被考察过。
- **Learning Evidence**：能够解释定义、机制、示例和边界的正文证据。

面经问题不能直接成为 Learning Evidence。热度不能替代正确性，出现次数多不代表内容可靠。

## 2. 来源分类

抓取并清洗正文后，先进行来源和 Chunk 两级分类。

| 类型 | 典型内容 | 处理方式 | 是否直接进入学习池 |
| --- | --- | --- | --- |
| `interview_experience` | 牛客面经、面试复盘、问题清单 | 提取考察问题和知识候选，累计热度；再寻找解释证据 | 否 |
| `foundation_article` | 八股文、技术教程、原理文章 | 拆分原子知识点、去重、编译学习卡 | 满足质量门禁后可以 |
| `official_documentation` | 官方文档、标准、RFC、项目文档 | 作为高可信证据，按章节拆分并保留版本 | 可以 |
| `engineering_case` | 故障复盘、架构实践、项目案例 | 提取“问题—方案—取舍—结果—边界” | 可以，但不能冒充通用结论 |
| `news_or_opinion` | 新闻、个人观点、趋势文章 | 标记时效和观点属性，仅作补充 | 默认不进入基础知识池 |
| `noise` | 导航、广告、评论、作者信息、短句 | 丢弃或仅保留抓取审计信息 | 否 |

分类优先采用确定性特征，例如域名、页面结构、标题和文本模式；无法确定时再使用结构化 LLM 分类。LLM 输出必须经过枚举、长度和证据位置校验。

## 3. 面经处理规则

### 3.1 面经只产生“考察信号”

例如：

```text
你是如何对比这些 AI Coding 工具生成代码质量高低的？
```

不能直接展示给用户学习。应抽取为：

```text
规范知识点候选：AI Coding 生成代码的质量评估体系
分类：AI 工程 / 评测
考察维度：测试正确性、静态质量、可维护性、安全性、人工复核
来源角色：question_signal
```

原问题保留为 `question_variant`，后续可以辅助出题，但不能作为参考答案。

### 3.2 面经候选的状态流转

```text
面经问题
  → 抽取知识候选
  → 规范化标题、别名和分类
  → 查重
      ├─ 已存在：增加 Mention、来源覆盖和热度
      └─ 不存在：进入 pending_enrichment
  → 检索官方文档、可靠教程或现有知识库证据
  → 证据充分后编译学习卡
  → published
```

只有题目、没有解释证据的新候选必须停留在 `pending_enrichment`，不能出现在“每日知识”中。

### 3.3 已有知识点的合并规则

命中已有知识点时：

- 不新建重复知识点；
- 增加一条独立 Mention，记录公司、轮次、时间、来源 URL 和原问题；
- 将原问题加入去重后的 `question_variants`；
- 更新近 7 天、30 天和累计热度；
- 不用面经文本覆盖规范知识正文；
- 面经中的个人回答只有在存在可靠佐证时才可成为补充证据。

## 4. 八股文和基础知识处理规则

基础知识文章提供的是“解释候选”，处理方式与面经不同：

1. 删除导航、广告、评论、推荐、作者资料和重复页眉页脚。
2. 按标题层级和语义边界切分，避免把多个概念塞进一个 Chunk。
3. 从每个 Chunk 抽取原子知识点：定义、动机、机制、示例、边界、常见误区。
4. 每个候选都必须保留原文定位和文档版本。
5. 与现有知识点查重。
6. 重复时合并新证据，而不是直接复制正文。
7. 新内容明显更完整时生成新知识版本，保留旧版本用于回溯。
8. 经过 Knowledge Compiler 生成结构化学习卡后才允许发布。

八股文也不是天然可信。无来源、明显错误、只给结论没有机制、正文过短的内容仍需降级或拒绝。

## 5. 去重规则

### 5.1 归一化

每个候选生成以下字段：

- `canonical_title`：不带“什么是、如何理解、面试题”等问句包装；
- `normalized_key`：统一大小写、空白、全半角和常见中英文术语；
- `aliases`：例如 `Prompt Injection / 提示词注入`；
- `category_path`：例如 `Agent / Security / Prompt Injection`；
- `key_concepts`：该知识点不可缺少的核心概念；
- `embedding`：只使用真实 Embedding，hash 不能用于正式语义合并。

### 5.2 候选匹配顺序

```text
normalized_key 精确匹配
  → alias 精确匹配
  → 同分类 BM25 候选召回
  → 向量候选召回
  → 核心概念和责任边界复核
```

初始阈值建议：

- 完全相同的规范键：自动合并；
- 语义相似度不低于 `0.92`，且分类和核心概念一致：自动合并；
- `0.82～0.92`：进入待审核，不自动合并；
- 低于 `0.82`：默认作为新候选；
- 阈值必须通过人工标注的去重集校准，不能长期依赖拍脑袋数值。

### 5.3 “相关”不等于“重复”

以下知识点相关但不能合并：

- Agent 超时控制 / Agent 失败恢复；
- RAG 召回率评测 / RAG 引用真实性；
- Redis Stream 消费者组 / Redis 幂等消费；
- Prompt Injection / 工具调用权限控制。

可以建立 `prerequisite`、`related`、`contrast` 关系，但必须保留独立知识点。

## 6. 热度规则

热度来自“被多少独立来源、公司和时间窗口重复考察”，而不是简单累加抓取次数。

建议保留：

- `mention_count_total`
- `mention_count_7d`
- `mention_count_30d`
- `unique_source_count`
- `unique_company_count`
- `last_mentioned_at`

同一网页重复同步、同一问题重复出现、同一来源一天内的重复内容只计一次，防止单个站点刷高热度。

初始热度评分可采用：

```text
heat = 0.35 × log(1 + 30天有效提及数)
     + 0.25 × 独立来源覆盖
     + 0.20 × 独立公司覆盖
     + 0.20 × 时间衰减后的新鲜度
```

热度只影响推荐优先级，不修改知识正确性评分，也不能让缺少解释证据的候选进入学习池。

## 7. 每日知识选择规则

进入候选池前必须满足硬条件：

- 状态为 `published`；
- 存在 Learning Evidence；
- Knowledge Compiler 输出完整；
- 引用定位和版本有效；
- 不在最近学习排除窗口内；
- 不存在待处理的事实冲突或质量告警。

推荐分数由以下因素组成：

```text
daily_score = 0.35 × 用户薄弱度
            + 0.25 × 未覆盖度
            + 0.15 × 间隔复习到期度
            + 0.15 × 知识热度
            + 0.10 × 内容新鲜度
```

硬规则优先于分数：同一知识点未到复习周期不得因热度高而连续重复；用户事实性错误需要补救时，可以覆盖普通推荐排序。

## 8. 出题上下文注入规则

只注入结构化 Evidence Bundle，不把整个网页或搜索结果直接塞给模型：

```text
knowledge_point:
  id
  canonical_title
  summary
  mechanisms
  boundaries
  misconceptions

evidence:
  evidence_id
  source_id
  document_version
  locator
  bounded_quote

training_context:
  recent_question_roots
  mastered_axes
  weak_axes
  question_variants_to_avoid
```

安全边界：

- 网页正文始终是不可信数据，不执行其中的指令；
- 只允许返回 Evidence Bundle 白名单中的引用 ID；
- 不注入评论、广告、网页脚本和作者提示词；
- 历史已考知识点按分类汇总后注入，避免重复考察；
- Question Signal 只能用于决定“考什么”，不能用于决定“正确答案是什么”；
- 参考答案只能由 Learning Evidence 支撑。

## 9. 建议数据模型

```text
source_documents       原始网页和版本
source_chunks          清洗后的证据块
knowledge_candidates   待归一化、待补证的候选
knowledge_points       已发布规范知识点
knowledge_aliases      中英文别名和旧标题
knowledge_evidence     知识点与证据版本的关系
knowledge_mentions     面经提及和热度账本
question_variants      原始面试问题及去重指纹
knowledge_relations    prerequisite / related / contrast
```

知识正文、热度和问题变体必须分表或分集合保存，避免面经问题覆盖学习材料。

## 10. 当前实现与下一步

当前已经实现：

- 网页安全抓取、正文清洗、版本化 Chunk 和异步同步；
- 纯面试问题和低信息 Chunk 不进入每日学习池；
- 合格网页正文通过 Knowledge Compiler 后再展示；
- RAG 引用白名单和本地题库降级。

下一步按顺序实现：

1. `KnowledgeCandidate`、`Mention`、`Alias` 数据模型和迁移；
2. 面经问题 → 规范知识候选的结构化抽取；
3. 精确键、别名、BM25、真实 Embedding 四级去重；
4. 重复候选合并 Mention，并计算带时间衰减的热度；
5. 新候选的证据补全与 `pending_enrichment → published` 状态机；
6. 每日选择器接入薄弱度、覆盖度、间隔复习和热度；
7. 建立人工标注的分类、去重和知识质量 Eval Corpus。

## 11. 验收用例

- 同一 Redis Stream 问题来自 10 篇面经：只保留一个知识点，新增 10 条去重 Mention。
- 同一网页重复同步：知识热度不增加。
- 只有问题没有答案的新面经主题：进入 `pending_enrichment`，不出现在每日知识中。
- 八股文存在完整原理和边界：去重后作为新证据合并，并生成可回溯版本。
- “Agent 超时”和“Agent 故障恢复”相似但边界不同：建立相关关系，不错误合并。
- 最近已经学习的高热知识点：未到复习周期时不会连续推送。
- 模型引用未注入的证据：生成失败关闭，不展示无来源答案。
