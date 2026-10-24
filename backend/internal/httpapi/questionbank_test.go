package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"offerpilot/backend/internal/questionbank"
)

type questionBankStub struct {
	request questionbank.SyncRequest
	trigger string
	status  questionbank.JobStatus
	err     error
}

func (stub *questionBankStub) Start(request questionbank.SyncRequest, trigger string) (questionbank.JobStatus, error) {
	stub.request = request
	stub.trigger = trigger
	return stub.status, stub.err
}

func (stub *questionBankStub) Status() questionbank.JobStatus { return stub.status }

func TestQuestionBankSyncEndpointStartsAsyncJob(t *testing.T) {
	updater := &questionBankStub{status: questionbank.JobStatus{ID: "job-1", State: "running", SourcesTotal: 1}}
	server, err := New(Config{}, Dependencies{Interview: &interviewStub{}, QuestionBank: updater})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/v1/knowledge/sync", strings.NewReader(`{"sourceIds":["source-one"],"dryRun":true}`))
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusAccepted {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
	if updater.trigger != "api" || !updater.request.DryRun || len(updater.request.SourceIDs) != 1 {
		t.Fatalf("unexpected request: %+v trigger=%q", updater.request, updater.trigger)
	}
	var status questionbank.JobStatus
	if err := json.Unmarshal(response.Body.Bytes(), &status); err != nil || status.ID != "job-1" {
		t.Fatalf("unexpected response: %+v err=%v", status, err)
	}
}

func TestQuestionBankSyncEndpointReportsConflict(t *testing.T) {
	updater := &questionBankStub{err: questionbank.ErrSyncRunning}
	server, err := New(Config{}, Dependencies{Interview: &interviewStub{}, QuestionBank: updater})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/api/v1/knowledge/sync", strings.NewReader(`{}`))
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "question_bank_sync_running") {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestQuestionBankStatusUnavailableWithoutConfiguration(t *testing.T) {
	server, err := New(Config{}, Dependencies{Interview: &interviewStub{}})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodGet, "/api/v1/knowledge/sync", nil)
	response := httptest.NewRecorder()
	server.Handler().ServeHTTP(response, request)
	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("status=%d body=%s", response.Code, response.Body.String())
	}
}
