[![CI](https://github.com/huanghaokun/OfferPilot-main/actions/workflows/ci.yml/badge.svg)](https://github.com/huanghaokun/OfferPilot-main/actions/workflows/ci.yml)
<div align="center">

# OfferPilot

**证据驱动的全栈 AI 面试 Agent 与持续 RAG 检索平台**

Go 1.26 Typed Agent Harness · Python FastAPI Continuous RAG · Next.js BFF · MCP Server · W3C TraceContext

![Go](https://img.shields.io/badge/Go-1.26-00ADD8?logo=go&logoColor=white)
![Python](https://img.shields.io/badge/Python-3.11+-3776AB?logo=python&logoColor=white)
![Next.js](https://img.shields.io/badge/Next.js-App%20Router-000000?logo=nextdotjs&logoColor=white)
![License: MIT](https://img.shields.io/badge/license-MIT-green.svg)

[架构概览](#️-架构概览) · [核心能力](#-核心能力) · [工程设计及基准测试](#-核心工程设计与可复现基准测试) · [MCP 与可观测](#-mcp-server-与跨服务可观测) · [快速开始](#-快速开始) · [验证命令](#-验证命令)

</div>

![OfferPilot 产品界面](./assets/offerpilot-banner.jpg)

---

## ✨ 项目简介

OfferPilot 是一个面向 AI / LLM 工程面试准备的全栈多语言应用，由三个职责清晰的独立层协作构成：

- **Go 核心后端 & Agent Harness（`backend/`）**：不依赖重型编排框架，基于 Go 标准库实现强类型子 Agent 调度、确定性策略状态机、SQLite Schema v3 持久化账本、SSE `Last-Event-ID` Pull-Push 混合事件流、MCP Server（`stdio` + HTTP）及 W3C `traceparent` 链路追踪。
- **Python 持续知识库与混合 RAG 微服务（`rag-service/`）**：基于 FastAPI 构建的独立检索服务，支持公网安全采集（SSRF / `robots.txt` / MIME 校验）、标题感知与 Contextual Retrieval 切片、原子版本切换、BM25 + Dense + RRF（`k=60`）混合检索、版本感知内存索引缓存及 CRAG 置信度门控。
- **Next.js 前端与 BFF（`web/`）**：负责交互工作台、PDF/DOCX 文本解析、受保护的 BFF 代理转发及 SSE 流式透传。

---

## 🏗️ 架构概览

```text
Browser (Next.js UI)
   │  上传/粘贴简历与 JD、模拟面试、诊断对话、查看脱敏执行轨迹
   ▼
Next.js BFF (web/src/app/api/*)
   │  PDF/DOCX 解析 · Bearer 鉴权代理 · SSE 流式透传 · 携带 traceparent
   ▼
Go Backend & Agent Harness (backend/ :3001)  ◄──►  offerpilot-mcp (stdio / POST /mcp)
   ├─ internal/harness/         强类型子 Agent 运行时（缓冲 Channel 信号量 + Context 超时）
   ├─ internal/interview/       模拟面试状态机 · derivePolicy 确定性策略 · SQLite v3 账本 · EventBroker · Eval 导出
   ├─ internal/jobmatch/        JD-简历证据加权语义匹配 Agent
   ├─ internal/resumediagnosis/ 多模态简历内容与版式诊断 Agent
   ├─ internal/knowledge/       本地 486 条 Markdown 内存 BM25 索引 + 远程 RAG 降级适配器
   ├─ internal/mcp/             MCP JSON-RPC 2.0 Server（Tools / Resources，stdio + HTTP）
   ├─ internal/observability/   W3C traceparent 中间件 · 跨服务 Transport · OTLP/HTTP JSON 导出
   └─ evals/                    Provider-free 离线确定性 CI 质量门禁
   │
   ▼ HTTP (自动透传 W3C traceparent；不可用时自动降级至本地 BM25)
Python Continuous RAG Microservice (rag-service/ :8080)
   ├─ crawler.py / parser.py    SSRF / robots / MIME 防护与正文清洗
   ├─ chunker.py                定长 / 标题感知 / Contextual Retrieval 上下文前缀切片
   ├─ database.py               SQLite WAL · SHA-256 去重 · 原子文档版本切换
   ├─ retrieval.py              BM25 + Dense + RRF(k=60) / Linear 融合 · 版本指纹内存快照缓存
   └─ crag.py                   CRAG 三态置信度门控（放行 / 双语术语扩展 / 库外噪声拒答）
```

---

## 🚀 核心能力

| 模块 | 核心功能 | 关键实现 |
| :--- | :--- | :--- |
| **自适应模拟面试** | JD/简历证据提取 → 出题 → 多维评估 → 动态追问 → 证据化报告 | 确定性策略引擎 `derivePolicy`（最大追问深度 `depth < 2` + 追问轴去重） |
| **高可靠持久化与断线恢复** | 防止连点/弱网重复计分，页面刷新后无感恢复进度 | SQLite Schema v3 账本、`clientAnswerId` 幂等占位、CAS 乐观锁、`context.WithoutCancel` 有界执行 |
| **SSE `Last-Event-ID` 断点续传** | 弱网重连不丢不重，实时低延迟推送会话事件 | SQLite 递增 `sequence` 历史重放 + `EventBroker` 内存唤醒（Pull-Push 混合）+ `: keepalive` |
| **JD 语义匹配 & 简历诊断** | 按硬性要求/职责/履历证据/加分项语义打分与章节改写 | 独立 Go Harness 子 Agent + 结构化输出校验 + PDF 页面多模态支持 |
| **持续知识库 & 混合 RAG** | 外部文档安全增量同步、混合检索、抗噪声拒答 | FastAPI 异步队列、Contextual 切片、BM25 + Dense + RRF、CRAG 门控、本地 486 条自动降级 |
| **MCP / 链路追踪 / 离线 Eval** | 向 Coding Agent 开放工具，全链路可排障，防质量退化 | `offerpilot-mcp`、W3C `traceparent`、Trace-to-Eval 导出、`backend/evals` CI 门禁 |

---

## 🧪 核心工程设计与可复现基准测试

### 1. SSE 流式推送方案对比（Pull 轮询 vs Pull-Push 混合）

对比短轮询、WebSocket 与 500ms 定时查库 SSE 后，系统采用 **SQLite 账本历史重放（Pull）+ 进程内 `EventBroker` 唤醒（Push）** 混合架构，通过“先订阅再重放 + 序列号去重”消除竞态窗口，并在慢消费发生序号缺口时自动回查 SQLite 自愈。

复现命令：

```bash
cd backend
go test -v -run "TestSSETradeoffComparison|TestSQLiteStoreSSEPullPushHybrid" ./internal/httpapi
```

本地 HTTP 环回实测结果：

| 指标 | 500ms 定时轮询 SQLite | Pull-Push 混合（`EventBroker`） |
| :--- | :--- | :--- |
| **事件推送 P50 / P95 延迟** | 323.3ms / 396.6ms | **< 1ms**（真实 SQLite 落库到推流约 **0.53ms**） |
| **20 并发空闲长连接 SQLite 无效读（1.1s）** | 40 次 | **0 次** |

---

### 2. Continuous RAG 多策略消融实验（28 篇真实文档 / 1,072 Chunks）

基于仓库内 `knowledge/` 目录下的 28 篇真实技术文档构建 30 题评测集（12 道库内技术题 + 10 道短/跨语言模糊题 + 8 道库外干扰噪声题），横向对比切片方式、融合策略与 CRAG 门控：

复现命令：

```bash
cd rag-service
python scripts/ablation_study.py
```

实测消融结果：

| 检索策略 | Recall@5 | MRR@5 | NDCG@5 | 库外误召回拦截率 | P95 延迟 (ms) |
| :--- | :---: | :---: | :---: | :---: | :---: |
| **S1: Fixed-500 + BM25** | 81.8% | 0.750 | 0.772 | 0.0% | 17.64 |
| **S2: Heading + Dense** | 59.1% | 0.432 | 0.461 | 0.0% | 20.74 |
| **S3: Heading + Linear (0.5/0.5)** | 90.9% | 0.742 | 0.778 | 0.0% | 26.64 |
| **S4: Heading + Hybrid RRF (k=60)** | 86.4% | 0.610 | 0.681 | 0.0% | 29.75 |
| **S5: Contextual + Hybrid RRF** | **90.9%** | **0.695** | **0.752** | 0.0% | 30.39 |
| **S6: Contextual + RRF + CRAG Gate** | **90.9%** | **0.695** | **0.754** | **100.0%** | 41.00 |

> **关键发现**：① Contextual `[文档 | 章节]` 前缀几乎零额外延迟，使 RRF Recall@5 从 `86.4%` 提至 `90.9%`、MRR@5 从 `0.610` 提至 `0.695`；② 排查发现中文单字重叠会抬高库外问题置信度，改用中文 2-gram + 长度 ≥ 2 英文词联合评分后，有效拦截测试集中的库外噪声查询且不降低库内 Recall@5。

---

### 3. RAG 检索性能优化：版本指纹内存索引缓存

针对每次检索全表读取 SQLite、反序列化向量并重复分词的瓶颈，引入基于文档版本指纹的内存快照缓存（预建倒排 BM25 与 L2 归一化单位向量点积，文档原子切版本后自动失效）。

复现命令：

```bash
cd rag-service
python scripts/benchmark_retrieval.py
```

1,000 Chunks（256 维，每模式 40 次查询）实测结果：

| 检索模式 | 优化前 P95 (全库现算) | 优化后 P95 (版本快照缓存) | Top-5 结果一致性 | SQLite 全表扫描次数 |
| :--- | :---: | :---: | :---: | :---: |
| **BM25** | 137.4ms | **11.8ms** | 40/40 (100%) | 120 → **1** |
| **Dense** | 210.6ms | **17.1ms** | 40/40 (100%) | 120 → **1** |
| **Hybrid (RRF k=60)** | 242.1ms | **20.7ms** | 40/40 (100%) | 120 → **1** |

---

## 🔌 MCP Server 与跨服务可观测

- **MCP Server（JSON-RPC 2.0，支持 `stdio` 与 `POST /mcp`）**
  - 本地 IDE（Cursor / Claude Code / Antigravity 等）可直接运行 `cd backend && go run ./cmd/offerpilot-mcp` 接入。
  - 暴露工具：`search_knowledge`、`match_resume_jd`、`export_eval_case`、`list_recent_traces`；暴露资源：`offerpilot://knowledge/stats`、`offerpilot://observability/traces`。
- **W3C TraceContext 链路透传与 OTLP 导出**
  - Go API 与 Python `rag-service` 透传 `traceparent` 与 `X-Trace-ID`，支持 `GET /api/v1/observability/traces` 查看脱敏 Span；配置 `OTEL_EXPORTER_OTLP_ENDPOINT` 后可异步导出 OTLP/HTTP JSON Span 至 Jaeger / Langfuse。
- **离线确定性 CI Eval 门禁与 Trace-to-Eval**
  - `backend/evals` 提供 provider-free 离线门禁（30 个固定用例、90 道唯一题、121 条证据引用有效率 100%、0 隐私词命中）；真实会话可通过 `GET /api/v1/interviews/{interviewId}/eval-case` 脱敏导出为回归用例。
- **Coding Agent 工程协作规范**
  - 仓库内置 [`AGENTS.md`](./AGENTS.md) 与 [`.agents/skills/`](./.agents/skills/)（`add-harness-agent`、`add-eval-case`），明确三语言架构边界、隐私不变量与验收门禁。

---

## 🎬 界面预览

| JD 证据加权语义匹配 | 多模态简历章节诊断 |
| :---: | :---: |
| ![JD 语义匹配](./assets/jd-match-semantic-analysis.png) | ![简历诊断](./assets/resume-multimodal-diagnosis.png) |

| 模拟面试可审计执行轨迹 | 证据化回答反馈与 Markdown 导出 |
| :---: | :---: |
| ![执行轨迹](./assets/mock-interview-agent-trace.png) | ![证据反馈](./assets/mock-interview-evidence-feedback.png) |

---

## ⚡ 快速开始

### 1. 环境配置

项目依赖 **Go 1.26**、**Python 3.11+**、**Node.js 24**。复制 `.env.example` 为 `.env` 并配置文本模型 Key（支持 OpenAI 兼容接口或 DeepSeek）：

```env
OFFERPILOT_TEXT_PROVIDER=deepseek
DEEPSEEK_API_KEY=sk-...
DEEPSEEK_BASE_URL=https://api.deepseek.com/v1
DEEPSEEK_MODEL=deepseek-chat

OFFERPILOT_RAG_URL=http://127.0.0.1:8080
OFFERPILOT_RAG_TIMEOUT=3s
```

### 2. 本地分终端启动

```bash
# 终端 1：启动 Python Continuous RAG 服务 (:8080)
cd rag-service
pip install -e ".[dev]"
uvicorn continuous_rag.api:app --host 127.0.0.1 --port 8080

# 终端 2：启动 Go 后端 API (:3001)
cd backend
go run ./cmd/offerpilot-api

# 终端 3：启动 Next.js Web UI (:3000)
cd web
npm install
npm run dev
```

访问 `http://localhost:3000`；健康检查探针：
- Go Liveness / Readiness：`http://127.0.0.1:3001/health/live` · `http://127.0.0.1:3001/health/ready`
- Python RAG Readiness：`http://127.0.0.1:8080/health/ready`
- Next.js BFF Health：`http://127.0.0.1:3000/api/health`

### 3. Docker Compose 一键编排

根目录 [`docker-compose.yml`](./docker-compose.yml) 已统一编排 `rag-service`、`api`、`web` 三服务及健康检查依赖：

```bash
docker compose up -d --build
```

---

## ✅ 验证命令

```bash
# 1. Go 单元测试、静态检查与离线 Eval 门禁
cd backend
go test ./...
go vet ./...
go run ./cmd/offerpilot-eval -pretty=false

# 2. Python Continuous RAG 测试与基准脚本
cd ../rag-service
pytest tests/test_tracing.py tests/test_retrieval_cache.py tests/test_crag_and_contextual.py
python scripts/benchmark_retrieval.py
python scripts/ablation_study.py

# 3. 前端单元测试与 Next.js 生产构建
cd ..
npx vitest run tests/unit
npm --prefix web run build
```

---

## License

[MIT](./LICENSE)
