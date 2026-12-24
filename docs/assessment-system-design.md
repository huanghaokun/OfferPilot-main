# 知识出题与能力考察系统设计

状态：第一阶段纵向闭环已实现，包含自适应追问、补充学习、学习报告、每日调度与通知 Outbox  
范围：每日知识点 → 学习 → 3 题测验 → 逐题反馈 → 综合得分  
最后更新：2026-11-13

## 1. 背景与设计结论

OfferPilot 已具备问题粒度的 Markdown 知识解析与 BM25 检索、typed Agent Harness、证据白名单校验、SQLite WAL/CAS、答案幂等提交、安全执行轨迹和面试复盘 UI。新能力不应改名复用“模拟面试”，也不应复制 `internal/interview` 聚合。

第一阶段新增独立领域包 `backend/internal/assessment`。领域包只依赖标准库和由自身定义的端口，不依赖 `JD`、`Resume`、`Candidate`、`Interview` 等面试概念。`knowledge`、`harness`、`httpapi` 和程序装配层通过适配器接入。面试功能保持原路由、存储表、类型和前端状态不变。当前交付“每日知识任务 → 阅读知识点 → 自适应完成 3 题 → 逐题评分与策略决策 → 学习报告”的可运行闭环；调度器负责按用户时区物化每日任务，通知通过幂等 Outbox 投递到站内页面。

关键设计决定如下：

1. 配置中的 `questionCount` 是整场考察的严格题目预算；前置题、追问和简化重试都消耗预算，模型不能扩大题量。
2. 流程由确定性 Policy 决定。模型只生成题目、评估答案和总结报告，不直接返回流程动作。
3. 每道题拥有独立、不可扩大的 Evidence Bundle；出题和评分只能使用该 Bundle。
4. 普通会话快照使用公开投影，不返回证据正文、参考答案、Prompt、模型原始响应或私有推理。
5. SQLite 与现有服务共用数据库文件，但使用独立的 `assessment_*` 表和独立 migration 账本，避免与 `interview_*` 表耦合。
6. 复用现有机制优先采用窄共享原语或适配器，不在第一阶段重构整个面试域。

## 2. 产品范围

### 2.1 本阶段目标

- 用户每天进入“知识考察”时获得一个按日期稳定选择的知识点，同一天刷新不会随机变化。
- 先展示知识内容和真实来源，再由用户主动开始今日测验。
- 首版每天一个知识点、3 题测验，每题提交后立即计算 0～100 分并展示正确性、完整性、深度、具体性、优点、缺口和参考回答；完成后展示平均分和各题得分。
- 测验结果按知识主题映射到现有 7 维能力雷达，与面试诊断分数按答题次数加权汇总。
- 低于 60 分或包含事实错误的题目自动进入错题集；用户可重新作答，复评结果持久化并更新错题掌握状态与雷达分数。
- 每日进度保存到 SQLite，页面刷新和服务重启后可以恢复；相同 `clientAnswerId` 不重复评分。
- 以下多题、自适应和报告能力作为兼容的后续扩展：
- 从知识库主题目录选择一个或多个主题。
- 配置难度、1～20 道题、语言和即时/延迟反馈。
- 从所选主题检索证据，生成第一题且不泄漏答案。
- 逐题提交文本答案并获得多维评分。
- 根据评估结果确定性地生成前置题、追问、简化题或切换知识点。
- 页面刷新或服务重启后恢复未完成考察。
- 完成后幂等生成分主题报告、错题和参考资料复盘。
- 提供安全执行事件，支持断线后从事件游标恢复。

### 2.2 非目标

- 操作系统、邮件和第三方 IM 通知、间隔复习、题库社交、排行榜。当前 Outbox 只投递到站内通知中心，但保留后续扩展通知渠道的状态与幂等边界。
- 语音答题、ASR、TTS。
- PostgreSQL、Redis、Kafka、向量数据库或 Kubernetes。
- 允许模型规划考察流程或自行增加题量。
- 展示 Prompt、原始模型响应或模型私有思维链。
- 在第一阶段抽取或重写全部 `interview` 持久化代码。
- 用规则生成的假结果冒充模型执行成功；模型不可用时返回稳定的可重试错误。

## 3. 现状审阅与复用关系

| 现有模块 | 已确认能力 | 新系统复用方式 | 不复用的部分 |
| --- | --- | --- | --- |
| `internal/knowledge` | `Entry`、Markdown Q 标题解析、不可变 BM25 `Index`、逐题检索 | 新增主题目录与 `AssessmentRetriever` 适配器；继续复用同一 `Index` | `InterviewRetriever` 的 `interview.KnowledgeQuery` 类型 |
| `internal/harness` | 注册 Agent/Tool、并发限制、结构化 JSON、超时、安全 trace | 注册 Question Generator、Answer Assessor、Report Generator；通过 typed adapter 调用 | 面试专属 Prompt、Profile、Planner |
| `internal/interview` | 证据白名单/修复重试思路、Policy、WAL、CAS、命令幂等、事件账本、Review 投影 | 复用设计模式；仅在确有价值时抽取小型无领域语义原语 | JD/Resume/Profile、面试 rubric、`interview_*` 聚合与路由 |
| `internal/httpapi` | Bearer 鉴权、请求大小限制、稳定错误投影、流式响应基础 | 增加独立 REST/SSE handler 并沿用中间件 | `/api/interview` 兼容投影与面试命名 |
| `web` | 单页模块导航、执行轨迹、Markdown、报告卡片、恢复辅助函数 | 新增 `AssessmentView`，复用纯展示组件与视觉 token | `InterviewView` 状态机和面试类型 |

依赖方向：

```text
assessment (domain + ports)
  ↑           ↑            ↑
knowledge   harness      sqlite/http adapters
  ↑                         ↑
             cmd/offerpilot-api (composition root)

interview 保持为平行领域，不被 assessment 导入，也不导入 assessment。
```

## 4. 领域模型

持久化根对象必须带 `schemaVersion`。第一版使用整数快照版本 `1`；对外 Review 使用语义版本 `1.0.0`。领域聚合版本 `version` 专用于乐观锁，两者不能混用。

### 4.1 枚举

```go
type SessionState string
const (
    StateCreated        SessionState = "created"
    StateAwaitingAnswer SessionState = "awaiting_answer"
    StateAssessing      SessionState = "assessing"
    StateCompleted      SessionState = "completed"
)

type PolicyAction string
const (
    ActionPrerequisite    PolicyAction = "prerequisite"
    ActionFollowUp        PolicyAction = "follow_up"
    ActionRetrySimplified PolicyAction = "retry_simplified"
    ActionAdvance         PolicyAction = "advance"
    ActionComplete        PolicyAction = "complete"
)
```

难度限定为 `easy | medium | hard`，反馈模式限定为 `immediate | deferred`，题型限定为 `concept | scenario | prerequisite | follow_up | simplified`。

### 4.2 核心结构

```go
type AssessmentSession struct {
    SchemaVersion   int
    ID              string
    ClientSessionID string
    Config          AssessmentConfig
    State           SessionState
    TopicCoverage   []TopicCoverage
    CurrentQuestion *Question
    AnswerRecords   []AnswerRecord
    EvidenceCatalog map[string]EvidenceItem // 私有，仅持久化和领域内部使用
    PendingAnswer   *PendingAnswer          // assessing 恢复点
    Report          *AssessmentReport
    Version         int64                   // CAS 聚合版本
    StartedAt       time.Time
    CompletedAt     time.Time
}

type AssessmentConfig struct {
    Topics       []string
    Difficulty   Difficulty
    QuestionCount int
    Language     string
    FeedbackMode FeedbackMode
}

type KnowledgeTopic struct {
    ID          string
    Name        string
    Description string
    SourceCount int
}

type TopicCoverage struct {
    TopicID        string
    CoveragePoints []CoveragePoint
    Score          int
}

type CoveragePoint struct {
    ID           string
    TopicID      string
    Label        string
    EvidenceRefs []EvidenceRef
    Priority     int
    AskedCount   int
    LastScore    int
}

type Question struct {
    ID              string
    RootID          string
    ParentID        string
    Text            string
    Type            QuestionType
    Difficulty      Difficulty
    CoveragePointID string
    EvidenceRefs    []EvidenceRef
    Adaptation      QuestionAdaptation
}

type AnswerRecord struct {
    Question       Question
    UserAnswer     UserAnswer
    Assessment     Assessment
    PolicyDecision PolicyDecision
    AnsweredAt     time.Time
}

type Assessment struct {
    Correctness   int // 0..5
    Completeness  int // 0..5
    Depth         int // 0..5
    Specificity   int // 0..5
    FactualErrors []string
    Strengths     []string
    Gaps          []KnowledgeGap
    EvidenceRefs  []EvidenceRef
}

type AssessmentReport struct {
    SchemaVersion  int
    OverallScore   int
    TopicScores    map[string]int
    Strengths      []string
    Weaknesses     []string
    WrongQuestions []WrongQuestion
    Recommendations []string
    EvidenceRefs   []EvidenceRef
    GeneratedAt    time.Time
}
```

`KnowledgeGap` 包含受限的 `kind`（`prerequisite | missing_detail | reasoning | factual_error`）和说明。它是语义评估结果，不是流程命令；Policy 根据分数、错误、Gap 类型和硬限制计算动作。

`EvidenceRef` 保存稳定 `sourceId`、`anchorId`、`locator` 和内部摘要哈希。证据正文存放在私有 `EvidenceCatalog`，普通 API 投影只返回可公开的来源标识。Review 在题目已作答后才解析并返回该题绑定的参考内容。

### 4.3 不变量

- `1 <= questionCount <= 20`；服务端硬上限同为 20。
- `topics` 去重后为 1～8 个，并且全部存在于主题目录。
- 所有分数都在 0～5，报告分数在 0～100。
- 当前问题的 `EvidenceRefs` 必须非空且全部存在于该题 Evidence Bundle。
- 每个 AnswerRecord 的题目必须是提交时的当前题。
- 已回答数量、已生成题数均不得超过配置题数。
- 单个 Root Question 适应深度不超过 2。
- 单个 CoveragePoint 默认最多 3 题，且仍受整场题量上限约束。
- `completed` 不允许再提交答案；报告只能在 `completed` 生成。
- Report 只能引用 AnswerRecord 中已经使用过的证据。
- 同一会话同一题只能接受一个逻辑答案；同一 `clientAnswerId` 同 payload 重放原结果，不同 payload 返回冲突。

## 5. 状态机与确定性 Policy

### 5.1 状态机

```mermaid
stateDiagram-v2
    [*] --> created: 创建会话
    created --> awaiting_answer: 首题生成并 CAS 提交
    created --> created: 生成失败，可安全重试
    awaiting_answer --> assessing: 领取 clientAnswerId 并持久化 PendingAnswer
    assessing --> awaiting_answer: 评估 + 下一题生成 + 原子提交
    assessing --> completed: 评估 + 完成决策 + 原子提交
    assessing --> awaiting_answer: 可重试失败，释放题目
    completed --> completed: 幂等读取/生成报告
```

`assessing` 是持久状态而不是仅存在于 HTTP 调用栈中。服务重启后可以通过 `PendingAnswer`、command 和 invocation 记录判断：复用已保存的模型结果、继续下一步，或把无法确认的调用标记为可重试。不会在没有已验证模型输出时生成机械评分。

### 5.2 Policy 输入

- 当前问题、Root 深度、难度和 CoveragePoint。
- 本次多维评分、事实错误、类型化 Gaps。
- 当前知识点已出题数和最后得分。
- 已回答/已生成题数、配置题量。
- 所有知识点的覆盖状态。

### 5.3 决策顺序

按下列顺序命中第一条规则，保证可测试和可解释：

1. 已回答数达到 `questionCount`，或所有目标 CoveragePoint 达到合格线且至少被问一次：`complete`。
2. Root 深度、知识点题数或总题数即将越界：不再追问；有未覆盖点则 `advance`，否则 `complete`。
3. `correctness <= 1` 或存在事实错误：`retry_simplified`，难度降低一级。
4. `correctness == 2` 且存在 `prerequisite` Gap：`prerequisite`，难度降低一级。
5. `correctness >= 3`，但 `completeness/depth/specificity` 任一低于 3 且存在明确 Gap：`follow_up`。
6. 其余情况：`advance`；强回答可以把下一 Root 的难度提高一级，但不改变题量。

每个 `PolicyDecision` 保存 `action`、稳定 `reasonCode`、可展示摘要、目标 CoveragePoint、Root、深度和下一题难度。测试断言 `reasonCode`，不依赖自然语言文案。

### 5.4 覆盖点选择

`advance` 后由确定性排序选择下一点：

1. 未问过优先；
2. 高 `priority` 优先；
3. 最近低分优先；
4. 当前主题之外的主题轮转优先；
5. 最后以稳定 ID 排序打破平局。

模型不参与 CoveragePoint 选择。这样可以在离线测试中完全重现流程。

## 6. 知识主题、检索与证据边界

### 6.1 主题目录

在 `knowledge.Index` 之上增加只读目录能力。初版按 Markdown 条目的 `Title` 和 `Source` 归组：

- Topic ID 使用规范化标题与来源集合的稳定哈希，不能使用数组下标。
- Topic Name 使用 Markdown 一级标题或 front matter title。
- Description 使用安全截断的公开描述；没有描述时为空，不从答案正文自动拼接。
- SourceCount 是唯一 Markdown source 数量。
- CoveragePoint 初版映射到知识条目问题，ID 复用稳定 `Entry.ID`。

这不改变现有 BM25 索引格式，也不影响 `InterviewRetriever`。

### 6.2 每题检索

领域端口：

```go
type KnowledgeRetriever interface {
    Topics(context.Context) ([]KnowledgeTopic, error)
    Retrieve(context.Context, RetrievalQuery) (EvidenceBundle, error)
}
```

`RetrievalQuery` 仅包含选中 Topic IDs、当前 CoveragePoint、前一题公开文本、上一轮 Gap 标签和目标难度。适配器将这些字段组成有长度上限的 BM25 query，并限定结果必须属于选中主题。

流程：

1. Policy 先选择 CoveragePoint。
2. Service 构造 RetrievalQuery。
3. `knowledge.AssessmentRetriever` 返回最多 5 条当前题证据。
4. Service 建立该题允许的 EvidenceRef 白名单。
5. Question Generator 只收到 CoveragePoint、当前 Bundle 和去敏历史摘要。
6. Answer Assessor 只收到当前题、用户答案和同一 Bundle；不收到其他题证据。
7. Agent 输出经过强类型、范围、白名单、重复题和泄漏检查。
8. 首次失败时附带允许证据和稳定错误原因进行一次修复调用；第二次失败返回 `grounding_failed`，不提交无依据题目或评分。

### 6.3 泄漏控制

| 数据 | 创建/普通快照 | 作答响应（即时） | Review | 安全 trace |
| --- | --- | --- | --- | --- |
| 题目文本 | 是 | 是 | 是 | 否 |
| 来源 ID/locator | 可返回最小元数据 | 是 | 是 | 否 |
| 证据正文/参考答案 | 否 | 仅当前已答题的必要引用 | 是，仅已答题 | 否 |
| 其他题证据 | 否 | 否 | 按已答题逐题隔离 | 否 |
| Prompt/原始模型输出/私有推理 | 否 | 否 | 否 | 否 |

问题文本还需经过答案泄漏扫描：若与证据答案正文存在超阈值连续片段或明显“答案是”模式，执行一次修复；仍失败则安全失败。

## 7. Agent 设计

### 7.1 Question Generator

输入：CoveragePoint、难度、题型、适应原因、当前 Evidence Bundle、最近问题的安全摘要。  
输出：`QuestionDraft{text, type, evidenceRefs}`。  
校验：非空、长度、题型、EvidenceRef 白名单、与最近 5 题的规范化 token/Jaccard 重复度、答案泄漏。

### 7.2 Answer Assessor

输入：当前题、用户答案（明确标注为不可信数据）、当前 Evidence Bundle、评分 rubric。  
输出：`AssessmentDraft{correctness, completeness, depth, specificity, factualErrors, strengths, gaps, evidenceRefs}`。  
校验：0～5 范围、列表长度、Gap kind 枚举、EvidenceRef 白名单；长答案不自动高分，短答案不自动低分。

### 7.3 Report Generator

输入：全部 AnswerRecord 的公开字段和每题已经绑定的证据。  
输出：总结、优势、薄弱项和建议草案。  
限制：不调用 Retriever，不接收全库，不得引用本次未使用证据。OverallScore、TopicScores、WrongQuestions 由确定性代码计算，模型只润色总结和建议。

### 7.4 Harness 适配

新增 `backend/internal/harness/assessment_agent.go` 注册三个 Agent ID：

- `assessment_question_generator`
- `assessment_answer_assessor`
- `assessment_report_generator`

适配器实现 `assessment.QuestionGenerator`、`assessment.AnswerAssessor`、`assessment.ReportGenerator`。Harness 的 trace 只记录排队、开始、成功/失败、耗时和安全阶段名，不记录 instruction、context、用户答案、证据或模型返回正文。

检索由 Service 在模型调用前完成；三个 Agent 不获授全库检索工具。现有 Tool 注册机制继续作为显式权限边界，但第一阶段不给这些 Agent 增加不必要的工具。

## 8. 持久化、一致性与恢复

### 8.1 Schema

使用同一个 `DB_PATH`，新增：

```sql
CREATE TABLE assessment_schema_migrations (
  version INTEGER PRIMARY KEY,
  applied_at_ms INTEGER NOT NULL
);

CREATE TABLE assessment_sessions (
  id TEXT PRIMARY KEY,
  client_session_id TEXT NOT NULL UNIQUE,
  schema_version INTEGER NOT NULL,
  state TEXT NOT NULL,
  version INTEGER NOT NULL CHECK (version >= 1),
  snapshot_json BLOB NOT NULL,
  created_at_ms INTEGER NOT NULL,
  updated_at_ms INTEGER NOT NULL
);

CREATE TABLE assessment_commands (
  id TEXT PRIMARY KEY,
  session_id TEXT NOT NULL,
  action TEXT NOT NULL,
  idempotency_key TEXT NOT NULL,
  subject_id TEXT NOT NULL DEFAULT '',
  request_hash TEXT NOT NULL,
  status TEXT NOT NULL CHECK (status IN ('pending','running','succeeded','failed')),
  result_json BLOB,
  error_json BLOB,
  created_at_ms INTEGER NOT NULL,
  updated_at_ms INTEGER NOT NULL,
  UNIQUE(session_id, idempotency_key),
  UNIQUE(session_id, action, subject_id)
);

CREATE TABLE assessment_model_invocations (
  id TEXT PRIMARY KEY,
  command_id TEXT NOT NULL,
  agent TEXT NOT NULL,
  request_hash TEXT NOT NULL,
  attempt INTEGER NOT NULL,
  status TEXT NOT NULL,
  result_json BLOB,
  error_json BLOB,
  created_at_ms INTEGER NOT NULL,
  updated_at_ms INTEGER NOT NULL,
  UNIQUE(command_id, agent, request_hash, attempt)
);

CREATE TABLE assessment_events (
  session_id TEXT NOT NULL,
  sequence INTEGER NOT NULL,
  event_id TEXT NOT NULL UNIQUE,
  command_id TEXT NOT NULL DEFAULT '',
  event_type TEXT NOT NULL,
  payload_json BLOB NOT NULL,
  created_at_ms INTEGER NOT NULL,
  PRIMARY KEY(session_id, sequence)
);
```

所有连接启用 `busy_timeout=5000`、WAL、`synchronous=NORMAL` 和 foreign keys。写入使用短事务；不在 SQLite 写事务内调用模型。

### 8.2 CAS 与原子提交

- `Save(session, expectedVersion)` 执行 `UPDATE ... WHERE id=? AND version=?`。
- 领取答案时先创建/读取 command，再 CAS 把会话置为 `assessing` 并保存 `PendingAnswer`。
- 模型调用在事务外完成，验证后的 invocation 结果先持久化。
- 最终短事务同时：CAS 更新快照、把 command 标记 succeeded、写结果 JSON、追加事件。
- 下一题只有在生成和校验成功后才进入聚合快照。
- CAS 失败不覆盖新状态；重新加载后，如果 command 已成功则重放原结果，否则返回冲突/恢复状态。

### 8.3 幂等

- `clientSessionId` 使创建请求可重放；相同配置返回原会话，不同配置返回 `idempotency_conflict`。
- `clientAnswerId` 是答案 command 的 idempotency key。
- 同一 key + 同一 request hash：pending/running 返回处理中，succeeded 返回原响应，failed 按可重试属性决定是否重新领取。
- 同一 key + 不同 hash：409。
- 同一 questionId + 不同 key 在已有成功答案时：409 `answer_already_committed`。
- 报告使用固定幂等键 `report:<sessionId>:v1`；已有报告直接返回，不再次调用模型。

网络调用无法在不依赖模型提供商幂等键的情况下实现严格“恰好一次”。本设计保证已提交成功结果永不重复调用；若进程在远端已执行但本地尚未保存响应的瞬间崩溃，只能在租约过期后安全重试，并在 trace 中标记 recovery attempt。若 provider 支持请求幂等键，适配器应传递 invocation ID 进一步收窄该窗口，不能虚假宣称严格 exactly-once。

### 8.4 重启恢复

- 启动时不篡改完整会话；只扫描过期 `running` command/invocation。
- GET 快照对 `assessing` 返回安全的 `processing` 状态，不暴露 PendingAnswer 正文。
- 使用同一 `clientAnswerId` 重试时，优先复用已持久化 invocation 结果；没有结果才重新调用。
- 前端以 session ID 和事件 sequence 恢复，不依赖内存中的 React 状态。

## 9. HTTP API

所有路由经过现有鉴权、CORS、请求大小限制和错误投影中间件。JSON 请求默认上限 256 KiB；答案文本额外限制 20,000 Unicode 字符。

### 9.1 路由

| 方法 | 路由 | 行为 |
| --- | --- | --- |
| GET | `/api/v1/assessment/topics` | 获取可选知识主题 |
| POST | `/api/v1/assessments` | 幂等创建会话并生成首题 |
| POST | `/api/v1/assessments/{assessmentId}/answers` | 提交当前题答案 |
| GET | `/api/v1/assessments/{assessmentId}` | 获取安全快照 |
| GET | `/api/v1/assessments/{assessmentId}/review` | 获取已答题复盘 |
| POST | `/api/v1/assessments/{assessmentId}/report` | 幂等生成/读取报告 |
| GET | `/api/v1/assessments/{assessmentId}/events` | SSE 事件流及游标恢复 |

创建请求沿用需求示例。成功响应只包含 ID、公开配置、状态、首题和进度，不包含参考答案或证据正文。

答案响应包含当前题反馈、Policy 决策的安全摘要、下一题（若有）、进度和 `reportReady`。延迟反馈模式在完成前只返回 `deferred=true`，但内部仍完成评分以驱动 Policy。

### 9.2 SSE

- `Content-Type: text/event-stream`。
- 每个事件设置 `id: <sequence>`、`event: <type>` 和去敏 JSON `data`。
- 同时支持 `Last-Event-ID` 与 `?after=<sequence>`；header 优先。
- 先重放持久化事件，再订阅进程内通知；通知只负责唤醒，事实来源仍是 SQLite。
- 事件示例：`session.created`、`question.ready`、`answer.started`、`assessment.ready`、`answer.committed`、`report.ready`、`operation.failed`。
- 事件不包含问题证据正文、答案、Prompt、模型原始输出或数据库错误。

### 9.3 稳定错误码

| HTTP | code | 含义 |
| --- | --- | --- |
| 400 | `assessment_validation` | 参数错误 |
| 401 | `unauthorized` | 鉴权失败 |
| 404 | `assessment_not_found` | 会话不存在 |
| 409 | `assessment_invalid_state` | 非法状态转换 |
| 409 | `assessment_version_conflict` | CAS 冲突 |
| 409 | `idempotency_conflict` | 同 key 不同请求 |
| 409 | `answer_already_committed` | 题目已有答案 |
| 413 | `request_too_large` | 请求体或答案过大 |
| 422 | `grounding_failed` | 结构/证据修复后仍不合法 |
| 503 | `assessment_unavailable` | 模型或检索暂不可用 |
| 500 | `assessment_internal` | 已投影的内部错误 |

响应不得包含 provider 名称、URL、API key、SQL、Prompt 或原始模型错误正文。

## 10. 前端设计

新增独立导航项和 `ViewType = 'assessment'`，显示名称固定为“知识考察”。不复用“模拟面试”名称，也不把 `InterviewView` 改造成多模式巨型组件。

建议文件：

```text
web/src/components/AssessmentView.tsx
web/src/components/assessment/AssessmentSetup.tsx
web/src/components/assessment/AssessmentQuestion.tsx
web/src/components/assessment/AssessmentReport.tsx
web/src/lib/assessment-client.ts
web/src/lib/assessment-recovery.ts
web/src/types/assessment.ts
web/src/app/api/assessment/route.ts
```

阶段：

1. `setup`：加载主题、选择主题/难度/题量/反馈方式。
2. `questioning`：显示题目、进度、文本输入和安全执行轨迹。
3. `feedback`：即时反馈、当前题证据、Policy 摘要和“下一题”。
4. `report`：总分、分主题得分、优势、薄弱点、错题、参考资料和再次考察。

恢复策略：

- localStorage 仅保存当前 assessment ID、当前 question ID 和最后 event sequence，不保存参考答案或完整证据。
- 加载时先 GET snapshot，再按 sequence 恢复事件。
- 已完成会话直接允许打开报告；报告不存在时显式触发幂等 report POST。
- 可复用 `ExecutionTimeline`、Markdown 渲染、卡片样式和纯展示列表；不得复用面试领域类型和恢复 reducer。

## 11. Review 与报告

普通快照返回：公开配置、状态、进度、当前问题、已答题的安全反馈摘要、是否可生成报告。它不序列化 `EvidenceCatalog`、PendingAnswer、模型 invocation 或参考答案。

Review 返回版本化 `AssessmentReviewSnapshot`：

- `schemaVersion: "1.0.0"`
- 会话时间、状态和配置
- 每个已答题的原题、用户答案、Assessment、PolicyDecision
- 仅该题绑定的参考资料和 locator
- 已完成时附报告；未完成时不附其他题资料

确定性报告计算：

- 单题分数：四维等权平均映射到 0～100；存在事实错误时最高 59。
- TopicScore：该主题已答题分数的算术平均；未覆盖主题标记 `unassessed`，不计入 Overall。
- OverallScore：按各主题已答题数量加权。
- WrongQuestions：`correctness <= 2` 或存在事实错误。

模型只生成总结性文字。若 Report Generator 不可用，接口返回 503 并保持报告未生成，不用机械文案伪装成功。

## 12. 测试策略

### 12.1 单元测试

- 状态机所有合法转换和非法转换。
- 五种 Policy 动作及稳定 reason code。
- Root 深度 2、CoveragePoint 3 题、整场 20 题和配置题量边界。
- 多主题覆盖轮转和稳定 tie-break。
- EvidenceRef 完整字段白名单、未授权引用、一次修复和安全失败。
- 问题答案泄漏与最近问题语义重复拒绝。
- 普通 snapshot 不包含 EvidenceCatalog、参考答案、Prompt 或 invocation。
- Review 只返回已答题绑定证据。
- 同 `clientAnswerId` 重放、不同 payload 冲突、同题不同 key 冲突。
- 并发 CAS 只有一个提交成功。
- SQLite WAL、migration 1 升级、关闭重开恢复。
- 过期 running command 恢复与已保存 invocation 复用。
- 报告幂等和未使用证据拒绝。

### 12.2 HTTP 测试

- 主题列表、创建、提交答案、快照、Review、报告。
- 非法状态、过大请求、答案字符上限、鉴权失败。
- 错误投影不包含内部细节。
- SSE `Last-Event-ID`/`after` 重放、断开重连和事件去敏。

### 12.3 Web 测试

- 配置校验与主题加载失败状态。
- clientAnswerId 在网络重试期间稳定。
- setup → questioning → feedback → report。
- 刷新恢复当前题、已提交反馈和完成报告。
- 延迟反馈不提前显示评分/参考资料。

### 12.4 离线 Eval Corpus

新增 `backend/evals/assessment/`，案例固定输入、允许证据和人工标签，至少统计：

- 主题相关性；
- 题目是否可由绑定证据回答；
- 幻觉 EvidenceRef；
- 多维评分与人工标签差异；
- 标准答案泄漏；
- 重复题；
- 结构化输出及修复成功情况。

评测命令只报告实际运行结果和样本数；基线文件记录模型、配置、日期和失败案例，不编造准确率或性能数字。CI 可先运行确定性 fixture，真实模型 eval 作为显式、带凭据的任务。

## 13. 实施计划与门禁

本文件确认前仅提交设计，不做大规模重构。确认后按以下小步实施，每步保持面试回归测试通过。

### 阶段 1：领域模型、Memory Store、Policy

- 新增 `internal/assessment/types.go`、`validation.go`、`state.go`、`policy.go`、`store.go`、`memory_store.go`。
- 完成不变量、状态机和 Policy 单元测试。
- 门禁：`go test ./internal/assessment`，无 LLM/SQLite 依赖。

### 阶段 2：知识适配与证据验证

- 为 `knowledge.Index` 增加主题只读视图和 assessment 检索适配器。
- 实现 Evidence Bundle、白名单、泄漏/重复检查。
- 门禁：现有 knowledge/interview 测试不变且通过。

### 阶段 3：SQLite 与 migration

- 新增 assessment 独立表、CAS、command、invocation、event 原子事务。
- 完成 migration、并发、重开和幂等测试。
- 只在发现完全相同且无领域语义的事务辅助代码时，抽取很小的共享包；不先做抽象。

### 阶段 4：三个 Agent 与 Service 闭环

- 注册三个 Harness Agent，接入强类型输出和一次修复。
- 完成 Start/Answer/Report/Review 和恢复流程。
- 门禁：fake Agent 覆盖全闭环；真实模型失败不产生假结果。

### 阶段 5：HTTP REST/SSE

- 添加独立路由、鉴权、大小限制、稳定错误和事件重放。
- 门禁：HTTP 契约、SSE 恢复和隐私测试通过。

### 阶段 6：Web UI 与恢复

- 添加“知识考察”入口、独立状态类型/BFF/页面。
- 复用纯展示组件，保持 InterviewView 行为不变。
- 门禁：前端测试、类型检查、生产构建通过。

### 阶段 7：Review、报告与 Eval

- 完成错题复盘、分主题报告、Eval Corpus 和运行说明。
- 记录实际 eval 输出，不设置未经测量的质量承诺。

### 阶段 8：完整回归与演示

- `go test ./...`
- Web 单元测试、`npm run build`
- 真实知识库 5 题人工演示：错误答案触发补救、好答案 advance、重复提交重放、刷新恢复、最终报告、引用可定位。
- 核对现有模拟面试、简历诊断、JD 匹配和语音入口未回归。

## 14. 设计确认点

实施前需要确认以下产品约束；当前文档给出推荐默认值：

1. `questionCount` 是否包含所有前置题/追问/简化题：推荐“包含”，保证模型绝不扩题。
2. 最大 Root 深度 2、单知识点最多 3 题、整场最多 20 题：推荐采用。
3. 主题初版按知识 Markdown 标题归组：推荐采用，后续可增加显式 front matter topic ID 而不破坏 API。
4. assessment 与 interview 共用 SQLite 文件但使用独立表：推荐采用，部署最简单且领域仍隔离。
5. 事件接口按需求实现真正 SSE；现有 interview 的 NDJSON trace/JSON event API 保持不变。

这些确认不会要求先重构现有面试模块；实现将从独立包和适配器开始。
