# Agent 面试检索100条 Draft 审核指南

数据文件：`evals/agent-interview-retrieval-draft-v0.1.json`

## 当前状态

- 总数：100；
- 精确/主题检索：70；
- 同义改写：20；
- 跨来源：10；
- `human_verified`：0；
- `draft`：100。

该数据集是根据当前4个来源和277个 Chunk 整理的候选集，不是人工 Gold。正式简历不能写“100条人工标注评测集”，直到逐条审核并冻结版本。

## 每条需要确认什么

1. Query 是否自然，不能只是复制标题；
2. `source_urls` 中的来源是否确实包含答案；
3. `relevant_headings` 是否覆盖所有明显相关的父标题和子标题；
4. 是否存在检索到但未标注的相关 Chunk；
5. 跨来源案例是否至少有两个来源能提供有用证据；
6. 不要因为某个检索器没命中就修改 Gold；Gold 依据内容相关性，不依据模型结果；
7. 完成内容检查后把 `review_status` 从 `draft` 改为 `human_verified`。

建议每次审核10～20条。先审核所有检索器的失败案例，再随机抽查成功案例，避免只看容易的数据。

## 验证命令

```powershell
python -m continuous_rag.cli eval-validate `
  --corpus evals/agent-interview-retrieval-draft-v0.1.json
```

验证内容包括：案例数、ID/Query 唯一性、类别分布、审核状态，以及来源URL和标题标签是否能在当前索引中找到。

## Draft 探索性评测

正式评测默认只读取 `human_verified`。当前全是 draft，必须显式允许：

```powershell
python -m continuous_rag.cli eval `
  --corpus evals/agent-interview-retrieval-draft-v0.1.json `
  --mode hybrid `
  --top-k 5 `
  --allow-draft
```

第一轮探索性结果（修复明显标注缺口前）为：BM25 Recall@5=0.92、Dense=0.90、Hybrid=0.94。这些结果只用于发现问题，不是正式质量指标。

首轮需要优先复核的案例：`AIR-003`、`AIR-026`、`AIR-050`、`AIR-071`、`AIR-074`、`AIR-079`、`AIR-080`、`AIR-081`、`AIR-085`、`AIR-087`、`AIR-089`、`AIR-090`、`AIR-095`、`AIR-098`。

