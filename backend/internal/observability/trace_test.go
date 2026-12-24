package observability

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestParseTraceparentValidAndInvalid(t *testing.T) {
	valid := "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"
	tc, ok := ParseTraceparent(valid)
	if !ok {
		t.Fatalf("expected valid traceparent to parse")
	}
	if tc.TraceID != "4bf92f3577b34da6a3ce929d0e0e4736" {
		t.Fatalf("unexpected trace ID: %s", tc.TraceID)
	}
	if tc.ParentSpanID != "00f067aa0ba902b7" {
		t.Fatalf("unexpected parent span ID: %s", tc.ParentSpanID)
	}
	if tc.SpanID == tc.ParentSpanID || len(tc.SpanID) != 16 {
		t.Fatalf("expected fresh 16-char child span ID, got %q", tc.SpanID)
	}
	if !tc.Sampled {
		t.Fatalf("expected sampled=true")
	}
	if !strings.HasPrefix(tc.Traceparent(), "00-4bf92f3577b34da6a3ce929d0e0e4736-") {
		t.Fatalf("unexpected formatted traceparent: %s", tc.Traceparent())
	}

	invalidCases := []string{
		"",
		"01-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01",
		"00-00000000000000000000000000000000-00f067aa0ba902b7-01",
		"00-4bf92f3577b34da6a3ce929d0e0e4736-0000000000000000-01",
		"00-short-00f067aa0ba902b7-01",
		"not-a-traceparent",
	}
	for _, raw := range invalidCases {
		if _, ok := ParseTraceparent(raw); ok {
			t.Errorf("expected invalid traceparent %q to fail", raw)
		}
	}
}

func TestRecorderRingBufferAndFilter(t *testing.T) {
	rec := NewRecorder(RecorderOptions{ServiceName: "offerpilot-api", Capacity: 2})
	now := time.Now().UTC()
	rec.Record(SpanRecord{TraceID: "aaa", SpanID: "1", Name: "s1", StartTime: now, EndTime: now.Add(5 * time.Millisecond)})
	rec.Record(SpanRecord{TraceID: "bbb", SpanID: "2", Name: "s2", StartTime: now, EndTime: now.Add(10 * time.Millisecond)})
	rec.Record(SpanRecord{TraceID: "aaa", SpanID: "3", Name: "s3", StartTime: now, EndTime: now.Add(15 * time.Millisecond)})

	all := rec.Snapshot(10, "")
	if len(all) != 2 {
		t.Fatalf("expected capacity 2, got %d", len(all))
	}
	if all[0].Name != "s3" || all[1].Name != "s2" {
		t.Fatalf("expected newest-first [s3, s2], got [%s, %s]", all[0].Name, all[1].Name)
	}

	filtered := rec.Snapshot(10, "bbb")
	if len(filtered) != 1 || filtered[0].Name != "s2" {
		t.Fatalf("unexpected filtered spans: %+v", filtered)
	}
}

func TestTransportPropagatesTraceparentAndRecordsSpan(t *testing.T) {
	var receivedHeader string
	peer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		receivedHeader = r.Header.Get(TraceparentHeader)
		w.WriteHeader(http.StatusOK)
	}))
	defer peer.Close()

	rec := NewRecorder(RecorderOptions{ServiceName: "offerpilot-api", Capacity: 16})
	client := &http.Client{
		Transport: &Transport{
			Base:        http.DefaultTransport,
			Recorder:    rec,
			PeerService: "continuous-rag",
		},
	}

	root := NewTraceContext()
	req, err := http.NewRequestWithContext(WithTraceContext(context.Background(), root), http.MethodGet, peer.URL+"/v1/catalog/topics", nil)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("do request: %v", err)
	}
	_ = resp.Body.Close()

	parsed, ok := ParseTraceparent(receivedHeader)
	if !ok {
		t.Fatalf("peer did not receive valid traceparent: %q", receivedHeader)
	}
	if parsed.TraceID != root.TraceID {
		t.Fatalf("expected propagated trace ID %s, got %s", root.TraceID, parsed.TraceID)
	}
	spans := rec.Snapshot(10, root.TraceID)
	if len(spans) != 1 {
		t.Fatalf("expected 1 client span, got %d", len(spans))
	}
	if spans[0].Kind != "client" || spans[0].Attributes["peer.service"] != "continuous-rag" {
		t.Fatalf("unexpected client span: %+v", spans[0])
	}
}

func TestRecorderExportsOTLPJSON(t *testing.T) {
	var (
		mu       sync.Mutex
		received map[string]any
		done     = make(chan struct{}, 1)
	)
	collector := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/traces" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		received = body
		mu.Unlock()
		select {
		case done <- struct{}{}:
		default:
		}
		w.WriteHeader(http.StatusOK)
	}))
	defer collector.Close()

	rec := NewRecorder(RecorderOptions{
		ServiceName:  "offerpilot-api",
		OTLPEndpoint: collector.URL,
	})
	now := time.Now().UTC()
	rec.Record(SpanRecord{
		TraceID:   NewTraceID(),
		SpanID:    NewSpanID(),
		Name:      "POST /api/match",
		Kind:      "server",
		Status:    "ok",
		StartTime: now,
		EndTime:   now.Add(20 * time.Millisecond),
	})

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatalf("timed out waiting for OTLP export")
	}
	mu.Lock()
	defer mu.Unlock()
	if _, ok := received["resourceSpans"]; !ok {
		t.Fatalf("expected resourceSpans in OTLP payload, got %+v", received)
	}
}
