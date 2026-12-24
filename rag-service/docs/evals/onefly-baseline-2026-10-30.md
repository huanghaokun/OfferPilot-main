# Onefly 单页检索基线（2026-10-30）

## 目的

验证 Continuous RAG v0.1 的最小闭环是否成立：公开网页能够被安全抓取、解析、分块和索引；相同内容不会重复生成版本；查询能够召回人工标注的相关标题。

测试来源：[Zero2Agent：什么是 Agent](https://onefly.top/zero2Agent/learn-agent-basic/01-what-is-an-agent/index.html)。网页正文只保存在本地忽略目录中的 SQLite，不提交到仓库。

## 固定条件

- Corpus：`evals/onefly-agent-basic-v0.1.json`
- 问题数：8
- 来源数：1
- Top-K：5
- Chunk：按 H1～H4 标题分段，最大 900 字符、重叠 120 字符、过滤小于 30 字符的片段
- Sparse：项目内 BM25 实现
- Dense：`hashing-lexical-384` 离线词法向量基线
- Fusion：RRF，`k=60`
- Rerank：query token 对标题和正文的覆盖率加权
- 相关性判断：返回 Chunk 同时匹配人工标注标题与该案例全部关键字

注意：`hashing-lexical-384` 不是语义 Embedding，因此本实验不能证明语义向量检索效果。

## 实验步骤

```powershell
cd rag-service
python -m pip install -e ".[dev]"
$env:RAG_DATABASE_PATH = "..\.runlogs\rag\onefly-v2.db"
python -m continuous_rag.cli init
python -m continuous_rag.cli add-source --name "Zero2Agent - 什么是 Agent" --url "https://onefly.top/zero2Agent/learn-agent-basic/01-what-is-an-agent/index.html"
python -m continuous_rag.cli sync <source_id>
python -m continuous_rag.cli sync <source_id>
python -m continuous_rag.cli eval --corpus evals/onefly-agent-basic-v0.1.json --top-k 5 --source-id <source_id>
```

## 结果

| 指标 | 结果 |
| --- | ---: |
| 首次同步 | succeeded |
| 首次文档版本 | 1 |
| 有效 Chunk | 10 |
| 第二次同步 | unchanged |
| 第二次文档版本 | 1 |
| Recall@5 | 1.000 |
| MRR@5 | 0.875 |
| nDCG@5 | 0.908 |

8 个问题都在前 5 个结果中找到相关 Chunk。6 个问题的相关结果排名第 1；“LLM + Context + Tools 组成公式”和“Agent 本质是执行”排名第 2，是下一轮检索优化的具体失败案例。

HTTP smoke test 同时验证：`/health/live` 与 `/health/ready` 返回 200；创建来源返回 201；同步返回 202 和 Job ID；异步任务完成后为 `succeeded`；抽取式回答 `grounded=true` 且返回 2 个白名单引用。

## 结论边界

本结果只是单页、8 条同域问题的功能性基线，样本太小且问题由同一页面派生，不能表述为“生产召回率 100%”。下一版至少需要：

1. 增加多来源、跨页面、同义改写、无答案和冲突资料案例；
2. 切换真实中文 Embedding，分别运行 BM25、Dense、Hybrid 消融实验；
3. 加入人工 relevance judgement，报告 Recall@5、MRR@10、nDCG@10 和置信区间；
4. 测量抓取到可查询的 freshness lag、重复向量化率、P50/P95 检索延迟和成本；
5. 引入真正的 Cross-Encoder Reranker 后再与当前轻量重排对比。

## 真实向量升级实验

在相同文档和 Chunk 上，将 `hashing-lexical-384` 替换为本地模型 `BAAI/bge-small-zh-v1.5`：

- 使用 Transformers 的 `[CLS]` pooling；
- 对向量执行 L2 归一化；
- Query 增加中文检索指令，Document 不增加；
- 输出维度为 512；
- 使用 CUDA 推理，不需要 Embedding API；
- 模型签名变化触发原文档的向量重建，文档版本仍保持 1。

固定同一组8条问题、Top-K=5，运行检索消融：

| 模式 | Recall@5 | MRR@5 | nDCG@5 |
| --- | ---: | ---: | ---: |
| BM25 | 1.000 | 1.000 | 1.000 |
| BGE Dense | 1.000 | 0.854 | 0.891 |
| BM25 + Dense + RRF | 1.000 | 0.875 | 0.908 |

这组数据的问题与原文标题高度相似，因此 BM25 表现最好；不能据此得出 Dense 或 Hybrid 无效。相反，该结果说明现有 sanity set 不足以评估语义召回。下一版需要增加同义改写、缩写、口语化表达和低词面重合问题，并在冻结测试集上重新比较。

本次墙钟时间中，Dense 首轮约16.8秒包含模型初始化，Hybrid 热运行处理8个查询约0.14秒；二者不是严格的 P50/P95 延迟测试，不能作为性能指标写入简历。

