package knowledge

import (
	"strings"
	"testing"
)

func TestKnowledgeCompilerReframesInterviewAnswerAsLearningCard(t *testing.T) {
	t.Parallel()
	entry := Entry{
		ID: "harness-1", Source: "agent/harness.md", Title: "Agent Engineering",
		Question: "Harness Engineering 是什么？如果让你构建一个 Harness 体系，你会做哪些工作？",
		markdown: `> 来源：某公司面试

**新手答**：“就是一个 Agent 框架，和 LangChain 差不多。”

**高手答**：

Harness Engineering 是通过模型外部工程体系约束、增强并验证 Agent 行为。

**三层结构**：

- 约束层：权限、预算和参数校验。
- 增强层：Skills、工具和上下文。
- 验证层：评测、日志和回归测试。

**工程实践**：

例如，模型只负责提出工具调用意图，代码层负责权限校验和执行。

Harness 不能保证模型永远正确，也不等于单一 Agent 框架。

**差距在哪**：新手把 Harness 等同于框架，高手能说明约束、增强和验证三层。面试官考的是系统思维。

**追问变体**：Harness 和 Workflow 有什么区别？`,
	}
	card, err := NewKnowledgeCompiler().Compile(entry)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(card.Summary, "模型外部") || len(card.Sections) < 2 {
		t.Fatalf("card did not retain the core explanation: %#v", card)
	}
	if len(card.Misconceptions) != 1 || !strings.Contains(card.Misconceptions[0], "LangChain") {
		t.Fatalf("beginner answer was not reframed as a misconception: %#v", card.Misconceptions)
	}
	if len(card.Boundaries) == 0 || !strings.Contains(strings.Join(card.Boundaries, " "), "不能保证") {
		t.Fatalf("boundaries were not extracted: %#v", card.Boundaries)
	}
	if len(card.QuickChecks) < 2 || card.CompilerVersion != KnowledgeCompilerVersion || len(card.SourceHash) != 64 {
		t.Fatalf("card metadata is incomplete: %#v", card)
	}
	rendered := RenderLearningCard(card)
	if strings.Contains(rendered, "**新手答**") || strings.Contains(rendered, "**高手答**") || strings.Contains(rendered, "面试官考的是") {
		t.Fatalf("rendered learning content leaked interview scaffolding: %s", rendered)
	}
}

func TestCompileAllIsStableAndPreservesProvenance(t *testing.T) {
	t.Parallel()
	index := NewIndex([]Entry{{
		ID: "point-1", Source: "rag/index.md", Title: "RAG", Question: "为什么要验证引用？",
		Excerpt: "引用验证可以避免模型伪造证据。",
	}})
	first, err := CompileAll(index)
	if err != nil {
		t.Fatal(err)
	}
	second, err := CompileAll(index)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 1 || first[0].Source != "rag/index.md" || first[0].LearningContent == "" {
		t.Fatalf("unexpected compiled artifact: %#v", first)
	}
	if first[0].LearningCard.SourceHash != second[0].LearningCard.SourceHash {
		t.Fatalf("compiler output is not stable: first=%#v second=%#v", first, second)
	}
}
