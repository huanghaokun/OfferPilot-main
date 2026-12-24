# 第二阶段：持续知识库与每日考察集成

状态：已实现可运行闭环  
范围：公开网页来源 → 安全抓取 → 清洗分块 → 版本化索引 → 检索预览 → 每日知识主题 → 白名单证据出题

知识来源分类、面经候选抽取、跨来源去重、热度和注入的完整规则见 [`knowledge-ingestion-and-injection-rules.md`](knowledge-ingestion-and-injection-rules.md)。当前页面只允许解释性正文进入学习池；后续候选归一化和热度账本必须遵循该规则实现。

## 端到端流程

```text
网页登记
  → SSRF / robots / MIME / 大小 / 重定向检查
  → 异步抓取与正文清洗
  → 标题感知分块
  → BM25 + Dense + RRF 索引
  → 原子切换当前文档版本
  → Continuous RAG Catalog API
  → Go CompositeAssessmentCatalog
  → 每日知识、出题、评分与引用校验
```

同步成功的网页来源会作为 `rag:<sourceId>` 主题加入“每日知识”下拉框。每日知识点按日期和当前 Chunk 集合稳定轮换，同一天刷新不会变化；在 Chunk 集合不变时，会遍历一轮后才重复。

出题 Agent 不获得全库检索工具。Go Service 只把当天选中的 Chunk 和对应 `evidenceRef` 交给模型，模型返回的引用必须命中白名单，否则执行一次结构化修复，仍失败则终止本次生成。

## 网页操作

“知识考察”页面的“持续知识库”面板支持：

- 登记公开网页、分类标签和每日同步周期；
- 查看来源版本、Embedding 模型和同步错误；
- 查看可学习 Chunk 与被过滤的题目型/低信息 Chunk 数量；
- 手动触发异步同步并观察 Job 状态；
- 使用 `BM25 | Dense | Hybrid` 做检索预览；
- 同步完成后刷新每日知识主题。

## 启动

`start-deepseek.cmd` 现在会同时启动：

1. Continuous RAG（`127.0.0.1:8080`）；
2. Go API（`127.0.0.1:3001`）；
3. Next.js Web（`127.0.0.1:3000`）。

首次运行如果缺少 RAG 基础依赖，脚本会安装 `rag-service`。真实本地 Embedding 需要额外安装 `local-embeddings` 依赖并配置模型。

## 配置

```env
OFFERPILOT_RAG_URL=http://127.0.0.1:8080
OFFERPILOT_RAG_TIMEOUT=3s
RAG_SERVICE_URL=http://127.0.0.1:8080
```

本地真实 Embedding 示例：

```env
RAG_EMBEDDING_PROVIDER=local-transformers
RAG_EMBEDDING_MODEL=BAAI/bge-small-zh-v1.5
RAG_EMBEDDING_DEVICE=auto
```

API Embedding 可使用 `openai-compatible`，并配置独立的 Base URL、API Key 和模型。聊天模型与 Embedding 配置不共用。

## 降级与边界

- RAG 服务未配置或临时不可用时，默认每日知识自动使用本地 Markdown 题库。
- 用户明确选择远程主题但服务不可用时返回可见错误，不会静默换成另一知识点。
- 默认 `hashing` provider 只是离线词法向量基线，不应宣传为语义检索；只有配置真实 Embedding 后，Dense 通道才具备真实语义能力。
- 当前分类标签由登记来源时填写，尚未实现 LLM 自动分类。
- 只有解释性正文会进入每日学习池；形如“来源于某面经的面试问题”的纯问题 Chunk 仍可检索，但只作为题库素材，不再冒充知识点。
- 当前部署是本地单实例，不宣称分布式任务调度或大规模向量数据库能力。
- 第三方网页正文只保存在本地数据库中，使用者仍需确认版权、robots 和数据使用许可。

## 验证

```powershell
.\test-offerpilot.cmd
```

统一脚本会执行 Continuous RAG Python 测试、知识适配器与 assessment Go 测试、全量 Go/TypeScript 测试、离线 Eval、Go Vet 和 Next.js 生产构建。
