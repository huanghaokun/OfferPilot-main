package assessment

import (
	"strings"
	"testing"
)

func TestSelectFrameworkTemplate(t *testing.T) {
	tests := []struct {
		name     string
		question string
		point    KnowledgePoint
		wantType string
	}{
		{name: "timeout has priority over generic failure", question: "Agent 工具调用超时失败后，重试应该怎么设计？", wantType: "timeout_retry"},
		{name: "incident response", question: "Agent 执行失败了应该怎么恢复？", wantType: "incident_response"},
		{name: "security", question: "如何防御 Prompt Injection 和越权工具调用？", wantType: "security_defense"},
		{name: "evaluation", question: "如何设计一套 RAG 效果评测指标？", wantType: "evaluation_design"},
		{name: "tradeoff", question: "Redis Stream 和 Kafka 应该如何选型和取舍？", wantType: "technology_tradeoff"},
		{name: "project", question: "介绍一个你负责落地的 Agent 项目", wantType: "project_experience"},
		{name: "architecture", question: "如何设计一个多 Agent 编排系统？", wantType: "architecture_design"},
		{name: "concept fallback", question: "什么是 MIME？", wantType: "concept_explanation"},
		{name: "knowledge metadata participates", question: "它有什么作用？", point: KnowledgePoint{Title: "系统超时控制"}, wantType: "timeout_retry"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := selectFrameworkTemplate(test.question, test.point)
			if got.typeName != test.wantType {
				t.Fatalf("selectFrameworkTemplate() type = %q, want %q", got.typeName, test.wantType)
			}
			if got.name == "" || got.memoryFormula == "" || len(got.steps) == 0 || got.fillableTemplate == "" || got.shortVersion == "" {
				t.Fatalf("framework %q is incomplete: %+v", got.typeName, got)
			}
		})
	}
}

func TestBuildAnswerFrameworkPersonalizesWeaknesses(t *testing.T) {
	evaluation := Evaluation{
		Correctness:   2,
		Completeness:  1,
		Depth:         2,
		Specificity:   1,
		Gaps:          []string{"没有说明失败分类"},
		FactualErrors: []string{"把所有错误都当成可重试错误"},
	}

	got := buildAnswerFramework(
		Question{Text: "Agent 执行失败时怎么处理？"},
		KnowledgePoint{Title: "Agent 故障恢复"},
		evaluation,
	)

	if got.Type != "incident_response" {
		t.Fatalf("framework type = %q, want incident_response", got.Type)
	}
	if got.TemplateVersion != answerFrameworkTemplateVersion {
		t.Fatalf("template version = %q, want %q", got.TemplateVersion, answerFrameworkTemplateVersion)
	}
	joined := strings.Join(got.PersonalizedGaps, "\n")
	for _, want := range []string{
		"先修正事实偏差：把所有错误都当成可重试错误",
		"没有说明失败分类",
		"完整处理链路",
		"方案背后的原因",
		"具体工程例子",
	} {
		if !strings.Contains(joined, want) {
			t.Errorf("personalized gaps %q do not contain %q", joined, want)
		}
	}
	if len(got.PersonalizedGaps) > 5 {
		t.Fatalf("personalized gaps should be concise, got %d", len(got.PersonalizedGaps))
	}
}

func TestBuildAnswerFrameworkProvidesPositiveNextStep(t *testing.T) {
	got := buildAnswerFramework(
		Question{Text: "什么是 RAG？"},
		KnowledgePoint{Title: "RAG 基础"},
		Evaluation{Correctness: 5, Completeness: 5, Depth: 5, Specificity: 5},
	)

	if len(got.PersonalizedGaps) != 1 || !strings.Contains(got.PersonalizedGaps[0], "压缩表述") {
		t.Fatalf("strong answer should receive a concise improvement hint, got %v", got.PersonalizedGaps)
	}
	if len(got.FollowUpDirections) == 0 {
		t.Fatal("framework should include likely follow-up directions")
	}
}
