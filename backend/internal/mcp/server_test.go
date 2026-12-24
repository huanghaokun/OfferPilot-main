package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"offerpilot/backend/evals"
	"offerpilot/backend/internal/interview"
	"offerpilot/backend/internal/knowledge"
	"offerpilot/backend/internal/observability"
)

type stubKnowledge struct{}

func (stubKnowledge) Len() int { return 486 }
func (stubKnowledge) Search(query string, limit int) []knowledge.Entry {
	return []knowledge.Entry{
		{ID: "kb-1", Title: "Agent Harness", Question: "How to bound sub-agents?", Excerpt: "Use context timeout and semaphore.", Score: 9.5},
	}
}

type stubExporter struct{}

func (stubExporter) ExportEvalCase(_ context.Context, interviewID string, opts interview.EvalExportOptions) (interview.EvalExportResult, error) {
	return interview.EvalExportResult{
		Case:       evals.Case{ID: opts.CaseID, Mode: "mixed", Seniority: "junior"},
		Evaluation: evals.CaseResult{ID: opts.CaseID, Passed: true},
	}, nil
}

func TestMCPStdioLifecycleAndTools(t *testing.T) {
	rec := observability.NewRecorder(observability.RecorderOptions{ServiceName: "offerpilot-api"})
	now := time.Now().UTC()
	rec.Record(observability.SpanRecord{TraceID: "abcd", SpanID: "1234", Name: "POST /api/match", Kind: "server", Status: "ok", StartTime: now, EndTime: now.Add(12 * time.Millisecond)})

	server := NewServer("offerpilot-mcp", "0.4.1")
	if err := RegisterOfferPilotCapabilities(server, OfferPilotDependencies{
		Knowledge:     stubKnowledge{},
		EvalExporter:  stubExporter{},
		Observability: rec,
	}); err != nil {
		t.Fatalf("register capabilities: %v", err)
	}

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"search_knowledge","arguments":{"query":"harness","limit":3}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"export_eval_case","arguments":{"interviewId":"iv-1","caseId":"reg-1"}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"resources/read","params":{"uri":"offerpilot://knowledge/stats"}}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := server.ServeStdio(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatalf("serve stdio: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 5 {
		t.Fatalf("expected 5 JSON-RPC responses (notification produces none), got %d:\n%s", len(lines), out.String())
	}

	var initResp Response
	if err := json.Unmarshal([]byte(lines[0]), &initResp); err != nil || initResp.Error != nil {
		t.Fatalf("initialize failed: %v %s", err, lines[0])
	}
	if !strings.Contains(lines[1], "search_knowledge") || !strings.Contains(lines[1], "export_eval_case") {
		t.Fatalf("tools/list missing expected tools: %s", lines[1])
	}
	if !strings.Contains(lines[2], "Agent Harness") {
		t.Fatalf("search_knowledge missing expected hit: %s", lines[2])
	}
	if !strings.Contains(lines[3], "reg-1") {
		t.Fatalf("export_eval_case missing caseId: %s", lines[3])
	}
	if !strings.Contains(lines[4], "486") {
		t.Fatalf("resources/read missing knowledge count: %s", lines[4])
	}
}

func TestMCPStreamableHTTPTransport(t *testing.T) {
	server := NewServer("offerpilot-mcp", "0.4.1")
	_ = RegisterOfferPilotCapabilities(server, OfferPilotDependencies{Knowledge: stubKnowledge{}})

	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"ping"}`))
	w := httptest.NewRecorder()
	server.ServeHTTP(w, req)

	if w.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", w.Code, w.Body.String())
	}
	var resp Response
	if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil || resp.Error != nil {
		t.Fatalf("unexpected ping response: %v %s", err, w.Body.String())
	}
}
