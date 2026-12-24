# Continuous RAG

一个独立的 Python RAG 子项目，目标是把“网页更新题库”扩展为可评测的持续更新知识系统：安全抓取网页，按内容变化增量建立版本化索引，通过 BM25 与 Dense 双路召回、RRF 融合和引用白名单回答问题。

## 已实现的闭环

```text
URL -> SSRF/robots/大小校验 -> HTML 正文与标题解析
    -> ETag / Last-Modified / content hash 变更检测
    -> 标题感知 Chunk -> Embedding -> SQLite 版本化索引原子切换
    -> BM25 + Dense -> RRF -> 轻量 rerank
    -> Extractive 或 OpenAI-compatible LLM 生成 -> Evidence 白名单校验
```

关键边界：

- 默认只抓取公开 HTTP(S) 地址，阻止凭据 URL、内网、回环、链路本地和云元数据地址；每次重定向后重新校验。
- 默认读取 `robots.txt`，并限制超时、响应类型、重定向次数与最大字节数。
- 同步接口返回 Job ID，抓取和索引由 worker 异步执行；同一 Source 同时只允许一个活动任务。
- Source 可配置 5 分钟到 7 天的同步周期；调度器发现到期来源后创建增量任务，进程重启会恢复未完成 Job。
- 文档版本和全部 Chunk 写入完成后才切换当前索引，旧版本保留，避免查询半成品。
- 模型输出被视为不可信，引用只能来自当前检索结果；越界引用、空引用、非法 JSON 均失败关闭。
- 默认 `hashing` 是离线可复现的词法向量基线，不应表述成语义 Embedding。切到真实 Embedding 后才能评估语义召回。

## 本地运行

```powershell
cd rag-service
python -m venv .venv
.\.venv\Scripts\Activate.ps1
python -m pip install -e ".[dev,local-embeddings,browser]"
Copy-Item .env.example .env
python -m continuous_rag.cli init
python -m uvicorn continuous_rag.api:app --app-dir src --reload --port 8080
```

环境变量不会自动从 `.env` 读取；可由 PowerShell、Docker Compose 或部署平台注入。默认数据库是 `./data/continuous-rag.db`。

Docker 运行：

```powershell
cd rag-service
docker compose up --build
```

## 用示例网页建立索引

注册来源：

```powershell
$body = @{
  name = "Zero2Agent - 什么是 Agent"
  url = "https://onefly.top/zero2Agent/learn-agent-basic/01-what-is-an-agent/index.html"
  tags = @("agent", "interview")
  sync_interval_minutes = 1440
} | ConvertTo-Json
$source = Invoke-RestMethod -Method Post -Uri http://127.0.0.1:8080/v1/sources -ContentType application/json -Body $body
$job = Invoke-RestMethod -Method Post -Uri "http://127.0.0.1:8080/v1/sources/$($source.id)/sync"
Invoke-RestMethod -Uri "http://127.0.0.1:8080/v1/sync-jobs/$($job.id)"
```

也可使用 CLI：

```powershell
python -m continuous_rag.cli add-source --name "Zero2Agent - 什么是 Agent" --url "https://onefly.top/zero2Agent/learn-agent-basic/01-what-is-an-agent/index.html"
python -m continuous_rag.cli sync <source_id>
python -m continuous_rag.cli search "Agent 和普通 LLM 应用有什么区别？" --top-k 5
python -m continuous_rag.cli ask "Agent 的最小闭环是什么？"
python -m continuous_rag.cli eval --corpus evals/onefly-agent-basic-v0.1.json --top-k 5 --source-id <source_id>
```

## 多页面集合采集

集合清单定义种子页、显式外部页面、允许自动发现的域名/路径、最大深度和最大页面数：

```powershell
python -m continuous_rag.cli collection-sync `
  --manifest config/agent-interview-collection.json
```

当前示例集合包含两个 Onefly 长文和两个牛客面经。Onefly 使用文章标题分块；牛客动态页面在静态响应只有 JS 空壳时使用无头浏览器，且只保留标题和编号面试问题，排除作者资料、评论、推荐与分享区域。牛客题目按题号拆成独立 Chunk，避免整份面经的语义相互稀释。

解析规则升级、需要忽略上游 HTTP 缓存并重新解析时：

```powershell
python -m continuous_rag.cli collection-sync `
  --manifest config/agent-interview-collection.json `
  --force
```

`--force` 表示重新抓取和解析，不代表自动改变 Chunk 参数。分块策略升级仍应建立单独的索引版本迁移。

自动发现默认是受限的：只有命中 `discovery_rules` 的同域/路径链接才能加入队列，并受 `max_depth` 与 `max_pages` 限制。示例真实清单目前把深度设为0，四个页面均为人工确认的显式来源；离线测试覆盖了深度1的链接发现与域外链接拒绝。

## 使用真实 Embedding 和 LLM

本地 Embedding 不需要 API。首次运行会从 Hugging Face 下载模型，之后使用本地缓存；有 CUDA 时可在本机 GPU 推理：

```powershell
$env:RAG_EMBEDDING_PROVIDER = "local-transformers"
$env:RAG_EMBEDDING_MODEL = "BAAI/bge-small-zh-v1.5"
$env:RAG_EMBEDDING_DEVICE = "cuda" # 没有可用 GPU 时改成 cpu 或 auto
$env:RAG_EMBEDDING_BATCH_SIZE = "16"
$env:RAG_EMBEDDING_QUERY_PREFIX = "为这个句子生成表示以用于检索相关文章："

# 模型变化时 sync 会只重建当前 Chunk 向量，不重新抓取或增加内容版本
python -m continuous_rag.cli sync <source_id>
python -m continuous_rag.cli search "如何让智能体根据反馈继续行动？" --mode dense
```

也可以使用 Embedding API：

```powershell
$env:RAG_EMBEDDING_PROVIDER = "openai-compatible"
$env:RAG_EMBEDDING_BASE_URL = "https://api.openai.com/v1"
$env:RAG_EMBEDDING_MODEL = "text-embedding-3-small"
$env:RAG_EMBEDDING_API_KEY = "..."
$env:RAG_LLM_BASE_URL = "https://api.deepseek.com"
$env:RAG_LLM_MODEL = "deepseek-chat"
$env:RAG_LLM_API_KEY = "..."
```

更换 Embedding 模型后，应重新同步生成同一模型空间中的文档向量；不要混用不同维度或模型的向量。

检索和评测均支持 `--mode bm25|dense|hybrid`。`bm25` 不加载向量模型；`dense` 只按余弦相似度排序；`hybrid` 使用 BM25、Dense 和 RRF。这样可以进行可解释的消融实验，而不是只报告一个综合结果。

## 评测口径

`evals/onefly-agent-basic-v0.1.json` 是针对单个示例页面的小型 sanity set：每个问题由人工标注相关标题。CLI 输出：

- `Recall@K`：有至少一个相关 Chunk 出现在前 K 的问题比例；
- `MRR@K`：第一个相关 Chunk 排名倒数的均值；
- `nDCG@K`：多个相关 Chunk 的排序质量。

它只能证明这一页、这一组问题上的检索行为，不能代表生产知识库的通用效果。正式简历指标需要扩大到独立标注的多来源测试集，并固定语料版本、Chunk 参数、Embedding 模型和 Top-K。

本次真实运行的固定基线见 [`docs/evals/onefly-baseline-2026-10-30.md`](docs/evals/onefly-baseline-2026-10-30.md)：首次生成版本 1 和 10 个 Chunk，第二次同步保持版本 1；8 条 sanity set 的 Recall@5 为 1.000、MRR@5 为 0.875、nDCG@5 为 0.908。不要脱离该实验口径引用这些数字。

多页面采集实验见 [`docs/evals/multi-page-baseline-2026-10-30.md`](docs/evals/multi-page-baseline-2026-10-30.md)。第三方网页正文仅存放在本地忽略数据库中；使用者仍需自行确认来源许可、robots 规则和数据使用范围。

## 100条检索测评集

候选集位于 `evals/agent-interview-retrieval-draft-v0.1.json`：70条精确/主题检索、20条同义改写、10条跨来源问题。所有条目当前均为 `draft`，不能表述为人工 Gold。

先验证结构和标签是否仍能映射到当前索引：

```powershell
python -m continuous_rag.cli eval-validate `
  --corpus evals/agent-interview-retrieval-draft-v0.1.json
```

探索性运行必须显式允许 draft：

```powershell
python -m continuous_rag.cli eval `
  --corpus evals/agent-interview-retrieval-draft-v0.1.json `
  --mode hybrid `
  --top-k 5 `
  --allow-draft
```

不带 `--allow-draft` 时只评估 `human_verified` 案例；当前会因为0条已审核案例而停止，防止把自动整理数据误当正式指标。审核步骤和首轮失败案例见 [`docs/evals/agent-interview-100-review-guide.md`](docs/evals/agent-interview-100-review-guide.md)。

示例内容版权属于原网站；本仓库不提交网页正文，只在用户主动同步时保存到本地数据库。使用前应确认来源许可和站点规则。

