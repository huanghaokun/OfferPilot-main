package interview

import (
	"strings"
	"testing"
)

func TestBuildEvalCaseFromSnapshotSanitizesAndEvaluates(t *testing.T) {
	snapshot := SessionSnapshot{
		InterviewID: "iv-001",
		State:       StateCompleted,
		Profile: Profile{
			JD: JDProfile{
				Title: "AI Agent Backend Intern",
			},
		},
		Turns: []SnapshotTurn{
			{
				Question: Question{
					ID:         "q1",
					Text:       "请结合 Go Harness 并发池设计，说明如何避免 goroutine 泄漏（联系 alice@example.com 或 13812345678）。",
					Kind:       QuestionKnowledge,
					Difficulty: DifficultyMedium,
					EvidenceRefs: []EvidenceRef{
						{SourceID: "kb-1", Kind: SourceKnowledge, AnchorID: "kb-go-pool", Locator: "knowledge/go-concurrency.md"},
					},
				},
				Feedback: AnswerFeedback{
					Summary: "候选人回答清晰，联系邮箱 bob@company.com 已脱敏。",
				},
			},
			{
				Question: Question{
					ID:         "q2",
					Text:       "你在 OfferPilot 项目中如何保证 clientAnswerId 幂等提交？",
					Kind:       QuestionProject,
					Difficulty: DifficultyHard,
					EvidenceRefs: []EvidenceRef{
						{SourceID: "res-1", Kind: SourceResume, AnchorID: "res-proj-1", Locator: "resume/projects#1"},
					},
				},
				Feedback: AnswerFeedback{
					Summary: "能说明 SQLite 唯一约束与冲突返回策略。",
				},
			},
		},
	}

	evalCase := BuildEvalCaseFromSnapshot(snapshot, EvalExportOptions{
		CaseID:         "reg-iv-001",
		Seniority:      "junior",
		PrivateMarkers: []string{"SECRET_CHAIN_OF_THOUGHT"},
	})

	if evalCase.ID != "reg-iv-001" {
		t.Fatalf("unexpected case ID: %s", evalCase.ID)
	}
	if evalCase.Mode != "mixed" {
		t.Fatalf("expected inferred mode mixed, got %s", evalCase.Mode)
	}
	if len(evalCase.Questions) != 2 {
		t.Fatalf("expected 2 questions, got %d", len(evalCase.Questions))
	}
	if strings.Contains(evalCase.Questions[0].Text, "alice@example.com") || strings.Contains(evalCase.Questions[0].Text, "13812345678") {
		t.Fatalf("expected PII to be redacted from question text: %s", evalCase.Questions[0].Text)
	}
	if strings.Contains(evalCase.PublicTexts[0].Text, "bob@company.com") {
		t.Fatalf("expected PII to be redacted from public text: %s", evalCase.PublicTexts[0].Text)
	}

	result := evaluateSingleCase(evalCase)
	if !result.Passed {
		t.Fatalf("expected valid exported case to pass eval gate, findings: %+v", result.Findings)
	}
}

func TestBuildEvalCaseDetectsMissingEvidenceRegression(t *testing.T) {
	snapshot := SessionSnapshot{
		InterviewID: "iv-bad",
		State:       StateAwaitingAnswer,
		CurrentQuestion: &Question{
			ID:         "q-missing-ref",
			Text:       "请解释分布式事务的两阶段提交。",
			Kind:       QuestionKnowledge,
			Difficulty: DifficultyMedium,
		},
	}
	evalCase := BuildEvalCaseFromSnapshot(snapshot, EvalExportOptions{CaseID: "reg-bad"})
	result := evaluateSingleCase(evalCase)
	if result.Passed {
		t.Fatalf("expected case without evidence refs to fail eval gate")
	}
}
