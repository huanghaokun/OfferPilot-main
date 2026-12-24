package assessment

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
)

func TestDailyAssessmentFlowAndIdempotentAnswer(t *testing.T) {
	t.Parallel()
	agent := &fakeAgent{}
	service := NewService(fakeCatalog{}, agent, NewMemoryStore())
	service.clock = fixedClock{value: time.Date(2026, 11, 13, 8, 0, 0, 0, time.UTC)}
	service.ids = &sequenceIDs{}

	start, err := service.Start(context.Background(), StartRequest{
		ClientSessionID: "client-1", Date: "2026-11-13", Difficulty: DifficultyMedium,
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if start.Session.State != StateAwaitingAnswer || start.Session.Question.Text == "" {
		t.Fatalf("unexpected start: %#v", start)
	}

	request := AnswerRequest{
		AssessmentID: start.Session.AssessmentID, QuestionID: start.Session.Question.ID,
		ClientAnswerID: "answer-1", Answer: "Use bounded evidence and verify the result.",
	}
	first, err := service.Answer(context.Background(), request)
	if err != nil {
		t.Fatalf("Answer: %v", err)
	}
	second, err := service.Answer(context.Background(), request)
	if err != nil {
		t.Fatalf("Answer replay: %v", err)
	}
	if first.Evaluation.Score != 85 || second.Evaluation.Score != first.Evaluation.Score {
		t.Fatalf("unexpected evaluation: first=%#v second=%#v", first, second)
	}
	if agent.assessCalls != 1 {
		t.Fatalf("assess calls=%d, want 1", agent.assessCalls)
	}

	request.Answer = "different"
	if _, err := service.Answer(context.Background(), request); err == nil {
		t.Fatal("reusing clientAnswerId with different payload succeeded")
	}
}

func TestGenerateQuestionRepairsUnknownEvidenceOnce(t *testing.T) {
	t.Parallel()
	agent := &fakeAgent{badQuestionOnce: true}
	service := NewService(fakeCatalog{}, agent, NewMemoryStore())
	service.ids = &sequenceIDs{}
	result, err := service.Start(context.Background(), StartRequest{
		ClientSessionID: "client-2", Date: "2026-11-13", Difficulty: DifficultyEasy,
	})
	if err != nil {
		t.Fatalf("Start: %v", err)
	}
	if result.Session.Question.EvidenceRefs[0].ID != "evidence-1" || agent.questionCalls != 2 {
		t.Fatalf("repair did not use canonical evidence: result=%#v calls=%d", result, agent.questionCalls)
	}
}

func TestDailyAssessmentCompletesAfterThreeQuestions(t *testing.T) {
	t.Parallel()
	service := NewService(fakeCatalog{}, &fakeAgent{}, NewMemoryStore())
	service.clock = fixedClock{value: time.Date(2026, 11, 13, 8, 0, 0, 0, time.UTC)}
	service.ids = &sequenceIDs{}
	started, err := service.Start(context.Background(), StartRequest{ClientSessionID: "client-3", Date: "2026-11-13"})
	if err != nil {
		t.Fatal(err)
	}
	question := started.Session.Question
	var latest AnswerResponse
	for index := 0; index < DailyQuestionCount; index++ {
		latest, err = service.Answer(context.Background(), AnswerRequest{
			AssessmentID: started.Session.AssessmentID, QuestionID: question.ID,
			ClientAnswerID: "answer-" + string(rune('1'+index)), Answer: "Ground the answer and validate citations.",
		})
		if err != nil {
			t.Fatalf("Answer %d: %v", index+1, err)
		}
		if index < DailyQuestionCount-1 {
			if latest.State != StateAwaitingAnswer || latest.NextQuestion == nil {
				t.Fatalf("answer %d did not produce a next question: %#v", index+1, latest)
			}
			question = *latest.NextQuestion
		}
	}
	if latest.State != StateCompleted || latest.NextQuestion != nil || latest.Progress.Answered != 3 || latest.OverallScore != 85 {
		t.Fatalf("unexpected final response: %#v", latest)
	}
	snapshot, err := service.Snapshot(context.Background(), started.Session.AssessmentID)
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Turns) != 3 || snapshot.Progress.Answered != 3 || snapshot.OverallScore != 85 {
		t.Fatalf("unexpected final snapshot: %#v", snapshot)
	}
}

func TestAdaptivePolicyCreatesFollowUpAndRemediation(t *testing.T) {
	t.Parallel()
	agent := &adaptiveAgent{}
	service := NewService(fakeCatalog{}, agent, NewMemoryStore())
	service.clock = fixedClock{value: time.Date(2026, 11, 13, 8, 0, 0, 0, time.UTC)}
	service.ids = &sequenceIDs{}
	started, err := service.Start(context.Background(), StartRequest{ClientSessionID: "adaptive-client", Date: "2026-11-13"})
	if err != nil {
		t.Fatal(err)
	}
	first, err := service.Answer(context.Background(), AnswerRequest{
		AssessmentID: started.Session.AssessmentID, QuestionID: started.Session.Question.ID,
		ClientAnswerID: "partial-answer", Answer: "partial",
	})
	if err != nil {
		t.Fatal(err)
	}
	if first.Decision.Action != ActionFollowUp || first.NextQuestion == nil || first.NextQuestion.Kind != QuestionKindFollowUp {
		t.Fatalf("first answer did not create follow-up: %#v", first)
	}
	second, err := service.Answer(context.Background(), AnswerRequest{
		AssessmentID: started.Session.AssessmentID, QuestionID: first.NextQuestion.ID,
		ClientAnswerID: "wrong-answer", Answer: "wrong",
	})
	if err != nil {
		t.Fatal(err)
	}
	if second.Decision.Action != ActionRemediation || second.Supplemental == nil || second.NextQuestion == nil || second.NextQuestion.Kind != QuestionKindRemediation {
		t.Fatalf("second answer did not create remediation: %#v", second)
	}
	final, err := service.Answer(context.Background(), AnswerRequest{
		AssessmentID: started.Session.AssessmentID, QuestionID: second.NextQuestion.ID,
		ClientAnswerID: "final-answer", Answer: "good",
	})
	if err != nil {
		t.Fatal(err)
	}
	if final.Decision.Action != ActionComplete || final.Report == nil || final.State != StateCompleted {
		t.Fatalf("final answer did not complete with report: %#v", final)
	}
	if len(agent.actions) != 3 || agent.actions[1] != ActionFollowUp || agent.actions[2] != ActionRemediation {
		t.Fatalf("question agent actions=%#v", agent.actions)
	}
}

func TestDailyScheduleMaterializesIdempotentOutbox(t *testing.T) {
	t.Parallel()
	store := NewMemoryStore()
	service := NewService(fakeCatalog{}, &fakeAgent{}, store)
	service.clock = fixedClock{value: time.Date(2026, 11, 13, 8, 0, 0, 0, time.UTC)}
	service.ids = &sequenceIDs{}
	configured, err := service.ConfigureSchedule(context.Background(), ConfigureScheduleRequest{
		ClientSessionID: "scheduled-client", Hour: 9, Minute: 30, TimeZone: "Asia/Shanghai", Enabled: true,
	})
	if err != nil || configured.Schedule == nil || !configured.Schedule.Enabled {
		t.Fatalf("ConfigureSchedule=%#v err=%v", configured, err)
	}
	first, err := service.RunDailyNow(context.Background(), "scheduled-client", "2026-11-13")
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.RunDailyNow(context.Background(), "scheduled-client", "2026-11-13")
	if err != nil {
		t.Fatal(err)
	}
	if first.TodayTask == nil || len(first.Notifications) != 1 || first.Notifications[0].Status != NotificationDelivered {
		t.Fatalf("unexpected first materialization: %#v", first)
	}
	if second.TodayTask == nil || len(second.Notifications) != 1 || second.Notifications[0].IdempotencyKey != first.Notifications[0].IdempotencyKey {
		t.Fatalf("outbox was not idempotent: first=%#v second=%#v", first, second)
	}
	acknowledged, err := service.AcknowledgeNotification(context.Background(), "scheduled-client", first.Notifications[0].ID)
	if err != nil || acknowledged.Notifications[0].Status != NotificationAcknowledged {
		t.Fatalf("AcknowledgeNotification=%#v err=%v", acknowledged, err)
	}
}

func TestMemoryStoreOptimisticLock(t *testing.T) {
	t.Parallel()
	store := NewMemoryStore()
	session := sampleSession()
	if err := store.Create(context.Background(), session); err != nil {
		t.Fatal(err)
	}
	updated := session
	updated.Version = 2
	if err := store.Save(context.Background(), updated, 0); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale Save error=%v", err)
	}
	if err := store.Save(context.Background(), updated, 1); err != nil {
		t.Fatalf("valid Save: %v", err)
	}
}

func TestTodayRefreshesLegacyTruncatedKnowledgePoint(t *testing.T) {
	t.Parallel()
	store := NewMemoryStore()
	session := sampleSession()
	session.KnowledgePoint = KnowledgePoint{
		ID: "point-1", TopicID: "topic-1", TopicName: "RAG", Title: "What is grounded generation?",
		LearningContent: "truncated...", Source: "rag.md",
	}
	if err := store.Create(context.Background(), session); err != nil {
		t.Fatal(err)
	}
	service := NewService(fakeCatalog{}, &fakeAgent{}, store)
	result, err := service.Today(context.Background(), TodayRequest{ClientSessionID: "client", Date: "2026-11-13"})
	if err != nil {
		t.Fatal(err)
	}
	if result.Session == nil || result.KnowledgePoint.LearningContent == "truncated..." {
		t.Fatalf("legacy knowledge point was not refreshed: %#v", result)
	}
	loaded, err := store.Load(context.Background(), session.ID)
	if err != nil || loaded.Version != 2 || loaded.KnowledgePoint.LearningContent == "truncated..." {
		t.Fatalf("refreshed snapshot was not persisted: %#v err=%v", loaded, err)
	}
}

func TestInsightsAndMistakeReviewUpdateRadarScore(t *testing.T) {
	t.Parallel()
	service := NewService(fakeCatalog{}, &reviewAgent{}, NewMemoryStore())
	service.clock = fixedClock{value: time.Date(2026, 11, 13, 8, 0, 0, 0, time.UTC)}
	service.ids = &sequenceIDs{}
	started, err := service.Start(context.Background(), StartRequest{ClientSessionID: "client-insights", Date: "2026-11-13"})
	if err != nil {
		t.Fatal(err)
	}
	answered, err := service.Answer(context.Background(), AnswerRequest{
		AssessmentID: started.Session.AssessmentID, QuestionID: started.Session.Question.ID,
		ClientAnswerID: "wrong-answer", Answer: "wrong",
	})
	if err != nil {
		t.Fatal(err)
	}
	if answered.Evaluation.Score != 40 {
		t.Fatalf("initial score=%d, want 40", answered.Evaluation.Score)
	}
	insights, err := service.Insights(context.Background(), "client-insights")
	if err != nil {
		t.Fatal(err)
	}
	if insights.MistakeCount != 1 || len(insights.Mistakes) != 1 || insights.Mistakes[0].Dimension != "rag" {
		t.Fatalf("unexpected initial insights: %#v", insights)
	}
	reviewed, err := service.Review(context.Background(), ReviewRequest{
		AssessmentID: started.Session.AssessmentID, QuestionID: started.Session.Question.ID,
		ClientReviewID: "review-1", Answer: "better",
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reviewed.Mastered || reviewed.Evaluation.Score != 100 {
		t.Fatalf("unexpected review: %#v", reviewed)
	}
	insights, err = service.Insights(context.Background(), "client-insights")
	if err != nil {
		t.Fatal(err)
	}
	if insights.MistakeCount != 0 || insights.MasteredCount != 1 || !insights.Mistakes[0].Mastered {
		t.Fatalf("review did not update insights: %#v", insights)
	}
	var rag DimensionScore
	for _, dimension := range insights.DimensionScores {
		if dimension.Dimension == "rag" {
			rag = dimension
		}
	}
	if rag.Score != 10 || rag.Count != 1 {
		t.Fatalf("radar score was not updated: %#v", rag)
	}
}

type fakeCatalog struct{}

func (fakeCatalog) Topics(context.Context) ([]Topic, error) {
	return []Topic{{ID: "topic-1", Name: "RAG", SourceCount: 1}}, nil
}

func (fakeCatalog) DailyPoint(context.Context, string, string) (KnowledgePoint, error) {
	return KnowledgePoint{
		ID: "point-1", TopicID: "topic-1", TopicName: "RAG", Title: "What is grounded generation?",
		LearningContent: "Grounded generation uses retrieved evidence and validates citations.", Source: "rag.md",
		EvidenceRefs: []EvidenceRef{{ID: "evidence-1", SourceID: "rag.md", Locator: "rag.md#evidence-1"}},
	}, nil
}

type fakeAgent struct {
	mu              sync.Mutex
	questionCalls   int
	assessCalls     int
	badQuestionOnce bool
}

type reviewAgent struct{}

type adaptiveAgent struct {
	actions []PolicyAction
}

func (a *adaptiveAgent) GenerateQuestion(_ context.Context, request QuestionRequest) (QuestionDraft, error) {
	a.actions = append(a.actions, request.Action)
	return QuestionDraft{Text: "Question " + string(rune('1'+len(request.PreviousQuestions))), EvidenceRefIDs: []string{"evidence-1"}}, nil
}

func (*adaptiveAgent) AssessAnswer(_ context.Context, request AssessRequest) (EvaluationDraft, error) {
	draft := EvaluationDraft{Correctness: 5, Completeness: 5, Depth: 5, Specificity: 5, Summary: "good", ReferenceAnswer: "Grounded answer", EvidenceRefIDs: []string{"evidence-1"}}
	if request.Answer == "partial" {
		draft.Correctness, draft.Completeness, draft.Depth, draft.Specificity = 3, 2, 2, 2
		draft.Gaps = []string{"Missing boundary"}
	}
	if request.Answer == "wrong" {
		draft.Correctness, draft.Completeness, draft.Depth, draft.Specificity = 1, 1, 1, 1
		draft.FactualErrors = []string{"Incorrect core concept"}
	}
	return draft, nil
}

func (*reviewAgent) GenerateQuestion(_ context.Context, request QuestionRequest) (QuestionDraft, error) {
	questions := []string{"How does grounded generation work?", "Which boundary keeps it grounded?", "How would you verify grounding?"}
	return QuestionDraft{Text: questions[len(request.PreviousQuestions)], EvidenceRefIDs: []string{"evidence-1"}}, nil
}

func (*reviewAgent) AssessAnswer(_ context.Context, request AssessRequest) (EvaluationDraft, error) {
	score := 5
	if request.Answer == "wrong" {
		score = 2
	}
	return EvaluationDraft{
		Correctness: score, Completeness: score, Depth: score, Specificity: score,
		Summary: "review result", ReferenceAnswer: "Use grounded evidence.", EvidenceRefIDs: []string{"evidence-1"},
	}, nil
}

func (a *fakeAgent) GenerateQuestion(_ context.Context, request QuestionRequest) (QuestionDraft, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.questionCalls++
	if a.badQuestionOnce && a.questionCalls == 1 {
		return QuestionDraft{Text: "Bad?", EvidenceRefIDs: []string{"invented"}}, nil
	}
	questions := []string{
		"How does grounded generation reduce hallucinations?",
		"What validation boundary should grounded generation enforce?",
		"Give an example of a grounded generation failure mode.",
	}
	index := len(request.PreviousQuestions)
	if index >= len(questions) {
		index = len(questions) - 1
	}
	return QuestionDraft{Text: questions[index], EvidenceRefIDs: []string{"evidence-1"}}, nil
}

func (a *fakeAgent) AssessAnswer(context.Context, AssessRequest) (EvaluationDraft, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.assessCalls++
	return EvaluationDraft{
		Correctness: 5, Completeness: 4, Depth: 4, Specificity: 4,
		Summary: "The answer is correct and sufficiently grounded.", Strengths: []string{"Uses evidence"},
		Gaps: []string{"Add a failure boundary"}, ReferenceAnswer: "Retrieve bounded evidence and validate every citation.",
		EvidenceRefIDs: []string{"evidence-1"},
	}, nil
}

type fixedClock struct{ value time.Time }

func (c fixedClock) Now() time.Time { return c.value }

type sequenceIDs struct{ next int }

func (g *sequenceIDs) NewID(prefix string) string {
	g.next++
	return prefix + "-" + string(rune('0'+g.next))
}

func sampleSession() Session {
	return Session{SchemaVersion: SnapshotSchemaVersion, ID: "assessment-1", ClientSessionID: "client", LearningDate: "2026-11-13", State: StateAwaitingAnswer, QuestionCount: DailyQuestionCount, Answers: []AnswerRecord{}, Version: 1}
}
