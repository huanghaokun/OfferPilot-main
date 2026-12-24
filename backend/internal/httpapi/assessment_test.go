package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"offerpilot/backend/internal/assessment"
)

func TestAssessmentHTTPFlow(t *testing.T) {
	service := &assessmentHTTPStub{}
	server, err := New(Config{ModelConfigured: true}, Dependencies{
		Interview: &interviewStub{}, Assessment: service,
	})
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		method string
		path   string
		body   string
		status int
	}{
		{http.MethodGet, "/api/v1/assessment/topics", "", http.StatusOK},
		{http.MethodGet, "/api/v1/assessment/today?date=2026-11-13", "", http.StatusOK},
		{http.MethodGet, "/api/v1/assessment/insights?clientSessionId=client", "", http.StatusOK},
		{http.MethodGet, "/api/v1/assessment/automation?clientSessionId=client&date=2026-11-13", "", http.StatusOK},
		{http.MethodPut, "/api/v1/assessment/schedule", `{"clientSessionId":"client","hour":9,"minute":0,"timeZone":"Asia/Shanghai","enabled":true}`, http.StatusOK},
		{http.MethodPost, "/api/v1/assessment/schedule/run", `{"clientSessionId":"client","date":"2026-11-13"}`, http.StatusOK},
		{http.MethodPost, "/api/v1/assessment/notifications/notification-1/ack", `{"clientSessionId":"client"}`, http.StatusOK},
		{http.MethodPost, "/api/v1/assessments", `{"clientSessionId":"client","date":"2026-11-13","difficulty":"medium"}`, http.StatusCreated},
		{http.MethodGet, "/api/v1/assessments/assessment-1", "", http.StatusOK},
		{http.MethodPost, "/api/v1/assessments/assessment-1/answers", `{"questionId":"question-1","clientAnswerId":"answer-1","answer":{"text":"answer"}}`, http.StatusOK},
		{http.MethodPost, "/api/v1/assessments/assessment-1/questions/question-1/reviews", `{"clientReviewId":"review-1","answer":{"text":"better answer"}}`, http.StatusOK},
	}
	for _, test := range tests {
		request := httptest.NewRequest(test.method, test.path, strings.NewReader(test.body))
		if test.body != "" {
			request.Header.Set("Content-Type", "application/json")
		}
		response := httptest.NewRecorder()
		server.Handler().ServeHTTP(response, request)
		if response.Code != test.status {
			t.Errorf("%s %s status=%d body=%s", test.method, test.path, response.Code, response.Body.String())
		}
	}
}

type assessmentHTTPStub struct{}

func (*assessmentHTTPStub) Topics(context.Context) ([]assessment.Topic, error) {
	return []assessment.Topic{{ID: "topic-1", Name: "RAG", SourceCount: 1}}, nil
}

func (*assessmentHTTPStub) Today(context.Context, assessment.TodayRequest) (assessment.TodayResponse, error) {
	return assessment.TodayResponse{Date: "2026-11-13", KnowledgePoint: httpKnowledgePoint()}, nil
}

func (*assessmentHTTPStub) Start(context.Context, assessment.StartRequest) (assessment.StartResponse, error) {
	return assessment.StartResponse{Session: httpAssessmentSession()}, nil
}

func (*assessmentHTTPStub) Answer(context.Context, assessment.AnswerRequest) (assessment.AnswerResponse, error) {
	return assessment.AnswerResponse{
		AssessmentID: "assessment-1", State: assessment.StateCompleted,
		Evaluation: assessment.Evaluation{Score: 80}, CompletedAt: time.Now(),
	}, nil
}

func (*assessmentHTTPStub) Review(context.Context, assessment.ReviewRequest) (assessment.ReviewResponse, error) {
	return assessment.ReviewResponse{AssessmentID: "assessment-1", QuestionID: "question-1", Evaluation: assessment.Evaluation{Score: 80}, Mastered: true, ReviewCount: 1}, nil
}

func (*assessmentHTTPStub) Insights(context.Context, string) (assessment.InsightsResponse, error) {
	return assessment.InsightsResponse{DimensionScores: []assessment.DimensionScore{{Dimension: "rag", Score: 8, Count: 1}}, TotalAnswered: 1, AverageScore: 8}, nil
}

func (*assessmentHTTPStub) Snapshot(context.Context, string) (assessment.SessionView, error) {
	return httpAssessmentSession(), nil
}

func (*assessmentHTTPStub) ConfigureSchedule(context.Context, assessment.ConfigureScheduleRequest) (assessment.AutomationView, error) {
	return assessment.AutomationView{Notifications: []assessment.Notification{}}, nil
}

func (*assessmentHTTPStub) Automation(context.Context, string, string) (assessment.AutomationView, error) {
	return assessment.AutomationView{Notifications: []assessment.Notification{}}, nil
}

func (*assessmentHTTPStub) RunDailyNow(context.Context, string, string) (assessment.AutomationView, error) {
	return assessment.AutomationView{Notifications: []assessment.Notification{}}, nil
}

func (*assessmentHTTPStub) AcknowledgeNotification(context.Context, string, string) (assessment.AutomationView, error) {
	return assessment.AutomationView{Notifications: []assessment.Notification{}}, nil
}

func httpKnowledgePoint() assessment.KnowledgePoint {
	return assessment.KnowledgePoint{ID: "point-1", TopicID: "topic-1", TopicName: "RAG", Title: "Grounding", LearningContent: "Use evidence.", Source: "rag.md"}
}

func httpAssessmentSession() assessment.SessionView {
	return assessment.SessionView{
		AssessmentID: "assessment-1", LearningDate: "2026-11-13", Difficulty: assessment.DifficultyMedium,
		State: assessment.StateAwaitingAnswer, KnowledgePoint: httpKnowledgePoint(),
		Question:  assessment.Question{ID: "question-1", Text: "Why ground an answer?", Difficulty: assessment.DifficultyMedium},
		StartedAt: time.Now(),
	}
}
