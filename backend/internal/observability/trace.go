// Package observability provides pure-Go W3C TraceContext (traceparent)
// propagation, sanitized span recording, and optional OTLP/HTTP JSON export
// (compatible with Langfuse, Jaeger, and OpenTelemetry Collector).
//
// Privacy invariant: spans must never include prompts, raw resume/JD prose,
// model private reasoning, API keys, or raw provider error bodies.
package observability

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"
)

const TraceparentHeader = "traceparent"

// TraceContext models a W3C TraceContext header (version 00).
type TraceContext struct {
	TraceID      string
	SpanID       string
	ParentSpanID string
	Sampled      bool
}

// Traceparent formats the context as a W3C traceparent header value.
func (tc TraceContext) Traceparent() string {
	flags := "00"
	if tc.Sampled {
		flags = "01"
	}
	return fmt.Sprintf("00-%s-%s-%s", tc.TraceID, tc.SpanID, flags)
}

// ParseTraceparent validates and parses a W3C traceparent header:
// "00-<32 lowercase hex trace-id>-<16 lowercase hex parent-id>-<2 hex flags>".
func ParseTraceparent(raw string) (TraceContext, bool) {
	parts := strings.Split(strings.TrimSpace(raw), "-")
	if len(parts) != 4 {
		return TraceContext{}, false
	}
	if parts[0] != "00" {
		return TraceContext{}, false
	}
	traceID, parentID, flags := parts[1], parts[2], parts[3]
	if !isValidHex(traceID, 32) || isAllZero(traceID) {
		return TraceContext{}, false
	}
	if !isValidHex(parentID, 16) || isAllZero(parentID) {
		return TraceContext{}, false
	}
	if !isValidHex(flags, 2) {
		return TraceContext{}, false
	}
	flagBytes, err := hex.DecodeString(flags)
	if err != nil || len(flagBytes) != 1 {
		return TraceContext{}, false
	}
	return TraceContext{
		TraceID:      strings.ToLower(traceID),
		SpanID:       NewSpanID(),
		ParentSpanID: strings.ToLower(parentID),
		Sampled:      (flagBytes[0] & 0x01) == 0x01,
	}, true
}

// NewTraceContext creates a fresh root TraceContext.
func NewTraceContext() TraceContext {
	return TraceContext{
		TraceID: NewTraceID(),
		SpanID:  NewSpanID(),
		Sampled: true,
	}
}

// NewChild derives a child span under the same trace ID.
func (tc TraceContext) NewChild() TraceContext {
	if tc.TraceID == "" {
		return NewTraceContext()
	}
	return TraceContext{
		TraceID:      tc.TraceID,
		SpanID:       NewSpanID(),
		ParentSpanID: tc.SpanID,
		Sampled:      tc.Sampled,
	}
}

type contextKey struct{}

// WithTraceContext attaches tc to ctx.
func WithTraceContext(ctx context.Context, tc TraceContext) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, contextKey{}, tc)
}

// FromContext extracts TraceContext if present.
func FromContext(ctx context.Context) (TraceContext, bool) {
	if ctx == nil {
		return TraceContext{}, false
	}
	tc, ok := ctx.Value(contextKey{}).(TraceContext)
	return tc, ok && tc.TraceID != "" && tc.SpanID != ""
}

// EnsureTraceContext returns an existing TraceContext or creates a new root one.
func EnsureTraceContext(ctx context.Context) (context.Context, TraceContext) {
	if tc, ok := FromContext(ctx); ok {
		return ctx, tc
	}
	tc := NewTraceContext()
	return WithTraceContext(ctx, tc), tc
}

// SpanRecord is a sanitized, OTel-aligned span record safe for inspection and export.
type SpanRecord struct {
	TraceID      string            `json:"traceId"`
	SpanID       string            `json:"spanId"`
	ParentSpanID string            `json:"parentSpanId,omitempty"`
	ServiceName  string            `json:"serviceName"`
	Name         string            `json:"name"`
	Kind         string            `json:"kind"` // server | client | internal
	Status       string            `json:"status"` // ok | error
	StartTime    time.Time         `json:"startTime"`
	EndTime      time.Time         `json:"endTime"`
	DurationMS   int64             `json:"durationMs"`
	Attributes   map[string]string `json:"attributes,omitempty"`
}

// Recorder stores recent sanitized spans in a bounded ring buffer and
// optionally forwards spans to an OTLP/HTTP JSON endpoint.
type Recorder struct {
	mu           sync.RWMutex
	serviceName  string
	capacity     int
	spans        []SpanRecord
	otlpEndpoint string
	otlpHeaders  map[string]string
	httpClient   *http.Client
}

type RecorderOptions struct {
	ServiceName  string
	Capacity     int
	OTLPEndpoint string
	OTLPHeaders  map[string]string
	HTTPClient   *http.Client
}

func NewRecorder(opts RecorderOptions) *Recorder {
	service := strings.TrimSpace(opts.ServiceName)
	if service == "" {
		service = "offerpilot-api"
	}
	cap := opts.Capacity
	if cap <= 0 {
		cap = 512
	}
	client := opts.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: 3 * time.Second}
	}
	return &Recorder{
		serviceName:  service,
		capacity:     cap,
		spans:        make([]SpanRecord, 0, cap),
		otlpEndpoint: strings.TrimRight(strings.TrimSpace(opts.OTLPEndpoint), "/"),
		otlpHeaders:  opts.OTLPHeaders,
		httpClient:   client,
	}
}

// ServiceName returns the configured service name.
func (r *Recorder) ServiceName() string {
	if r == nil {
		return "offerpilot-api"
	}
	return r.serviceName
}

// Record stores a span in the bounded ring buffer and asynchronously exports
// it if an OTLP endpoint is configured.
func (r *Recorder) Record(span SpanRecord) {
	if r == nil {
		return
	}
	if span.ServiceName == "" {
		span.ServiceName = r.serviceName
	}
	if span.DurationMS == 0 && !span.EndTime.IsZero() && !span.StartTime.IsZero() {
		span.DurationMS = span.EndTime.Sub(span.StartTime).Milliseconds()
	}

	r.mu.Lock()
	if len(r.spans) >= r.capacity {
		copy(r.spans, r.spans[1:])
		r.spans[len(r.spans)-1] = span
	} else {
		r.spans = append(r.spans, span)
	}
	endpoint := r.otlpEndpoint
	r.mu.Unlock()

	if endpoint != "" {
		go r.exportOTLP(span)
	}
}

// Snapshot returns up to limit most recent spans (newest first), optionally filtered by traceID.
func (r *Recorder) Snapshot(limit int, traceID string) []SpanRecord {
	if r == nil {
		return nil
	}
	if limit <= 0 {
		limit = 100
	}
	filter := strings.ToLower(strings.TrimSpace(traceID))

	r.mu.RLock()
	defer r.mu.RUnlock()

	out := make([]SpanRecord, 0, min(limit, len(r.spans)))
	for i := len(r.spans) - 1; i >= 0 && len(out) < limit; i-- {
		span := r.spans[i]
		if filter != "" && strings.ToLower(span.TraceID) != filter {
			continue
		}
		out = append(out, span)
	}
	return out
}

// Transport wraps an http.RoundTripper to inject W3C traceparent headers and
// record client-side spans for cross-service calls (e.g., Go API -> Python RAG).
type Transport struct {
	Base        http.RoundTripper
	Recorder    *Recorder
	PeerService string
}

func (t *Transport) RoundTrip(req *http.Request) (*http.Response, error) {
	base := t.Base
	if base == nil {
		base = http.DefaultTransport
	}
	ctx, parent := EnsureTraceContext(req.Context())
	child := parent.NewChild()

	cloned := req.Clone(WithTraceContext(ctx, child))
	cloned.Header.Set(TraceparentHeader, child.Traceparent())

	started := time.Now().UTC()
	resp, err := base.RoundTrip(cloned)
	finished := time.Now().UTC()

	status := "ok"
	attrs := map[string]string{
		"http.method": req.Method,
		"http.path":   req.URL.Path,
	}
	if t.PeerService != "" {
		attrs["peer.service"] = t.PeerService
	}
	if err != nil {
		status = "error"
		attrs["error.class"] = "transport_error"
	} else if resp != nil {
		attrs["http.status_code"] = fmt.Sprintf("%d", resp.StatusCode)
		if resp.StatusCode >= 500 {
			status = "error"
		}
	}

	if t.Recorder != nil {
		t.Recorder.Record(SpanRecord{
			TraceID:      child.TraceID,
			SpanID:       child.SpanID,
			ParentSpanID: child.ParentSpanID,
			Name:         fmt.Sprintf("HTTP %s %s", req.Method, req.URL.Path),
			Kind:         "client",
			Status:       status,
			StartTime:    started,
			EndTime:      finished,
			DurationMS:   finished.Sub(started).Milliseconds(),
			Attributes:   attrs,
		})
	}
	return resp, err
}

// exportOTLP sends a single span in standard OTLP/HTTP JSON format (/v1/traces).
func (r *Recorder) exportOTLP(span SpanRecord) {
	payload := buildOTLPPayload(span)
	body, err := json.Marshal(payload)
	if err != nil {
		return
	}
	url := r.otlpEndpoint
	if !strings.HasSuffix(url, "/v1/traces") {
		url += "/v1/traces"
	}
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range r.otlpHeaders {
		req.Header.Set(k, v)
	}
	resp, err := r.httpClient.Do(req)
	if err != nil {
		return
	}
	_ = resp.Body.Close()
}

func buildOTLPPayload(span SpanRecord) map[string]any {
	attrs := make([]map[string]any, 0, len(span.Attributes))
	for k, v := range span.Attributes {
		attrs = append(attrs, map[string]any{
			"key":   k,
			"value": map[string]string{"stringValue": v},
		})
	}
	kindCode := 1 // SPAN_KIND_INTERNAL
	switch span.Kind {
	case "server":
		kindCode = 2
	case "client":
		kindCode = 3
	}
	statusCode := 1 // STATUS_CODE_OK
	if span.Status == "error" {
		statusCode = 2 // STATUS_CODE_ERROR
	}
	otlpSpan := map[string]any{
		"traceId":           span.TraceID,
		"spanId":            span.SpanID,
		"name":              span.Name,
		"kind":              kindCode,
		"startTimeUnixNano": fmt.Sprintf("%d", span.StartTime.UnixNano()),
		"endTimeUnixNano":   fmt.Sprintf("%d", span.EndTime.UnixNano()),
		"attributes":        attrs,
		"status":            map[string]any{"code": statusCode},
	}
	if span.ParentSpanID != "" {
		otlpSpan["parentSpanId"] = span.ParentSpanID
	}
	return map[string]any{
		"resourceSpans": []map[string]any{
			{
				"resource": map[string]any{
					"attributes": []map[string]any{
						{
							"key":   "service.name",
							"value": map[string]string{"stringValue": span.ServiceName},
						},
					},
				},
				"scopeSpans": []map[string]any{
					{
						"scope": map[string]string{"name": "offerpilot.observability"},
						"spans": []map[string]any{otlpSpan},
					},
				},
			},
		},
	}
}

func NewTraceID() string { return randomHex(16) }
func NewSpanID() string  { return randomHex(8) }

func randomHex(byteLen int) string {
	buf := make([]byte, byteLen)
	_, _ = rand.Read(buf)
	return hex.EncodeToString(buf)
}

func isValidHex(s string, expectedLen int) bool {
	if len(s) != expectedLen {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func isAllZero(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] != '0' {
			return false
		}
	}
	return true
}
