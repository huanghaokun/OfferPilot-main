# Knowledge Compiler

OfferPilot 保留 `knowledge/` 中原始面试问答作为证据源，在 Go 后端启动时将每个问题块编译为结构化学习卡。原始 Markdown 不会被覆盖。

## 编译流程

```text
原始问答块
→ 识别新手答/高手答/差距/追问变体
→ 去除来源和面试脚手架
→ 提取摘要、核心章节、示例和边界
→ 将新手回答重构为常见误区
→ 生成学习目标、前置知识和快速自测
→ 写入来源哈希与编译器版本
→ 渲染为学习卡并供 RAG 出题使用
```

运行时由 `AssessmentCatalog` 在初始化时一次性编译并缓存全部学习卡。每日知识接口同时返回结构化 `learningCard` 和向后兼容的 `learningContent`。前端优先渲染 `learningCard`。

## 导出和检查

在 `backend` 目录执行：

```powershell
go run ./cmd/offerpilot-knowledge-compile `
  -knowledge ../knowledge `
  -output ../data/compiled-knowledge.json
```

如果系统使用项目自带的便携 Go，可将 `go` 替换为：

```text
%LOCALAPPDATA%\OfferPilotTools\go1.26.5\go\bin\go.exe
```

导出文件包含 `schemaVersion`、`compilerVersion`、条目数量、结构化学习卡和渲染后的学习内容，可用于人工抽查、离线评测和后续向量索引。

## 设计边界

- 编译器只重新组织已有证据，不生成新的事实。
- 未明确提到的边界不会被自动编造，页面会显示“暂未提取到明确边界”。
- 原始问答仍供面试功能使用，知识考察只消费编译后的学习卡。
- `sourceHash` 用于判断源内容是否变化，`compilerVersion` 用于触发规则升级后的重新编译。
