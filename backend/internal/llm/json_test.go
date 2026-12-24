package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type structuredAnswer struct {
	Answer string   `json:"answer"`
	Score  int      `json:"score"`
	Notes  []string `json:"notes"`
}

func TestDecodeJSONStrictAndAtomic(t *testing.T) {
	t.Parallel()

	want := structuredAnswer{Answer: "kept", Score: 9}
	got := want
	if err := DecodeJSON(`{"answer":"changed","score":3,"notes":[],"extra":true}`, &got); err == nil {
		t.Fatal("DecodeJSON accepted an unknown field")
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("destination changed after invalid JSON: got %#v want %#v", got, want)
	}

	if err := DecodeJSON("```json\n{}\n```", &got); err == nil {
		t.Fatal("DecodeJSON accepted Markdown-wrapped JSON")
	}
	if err := DecodeJSON(`{"answer":"ok","score":4,"notes":["clear"]}`, &got); err != nil {
		t.Fatalf("DecodeJSON rejected valid JSON: %v", err)
	}
	if got.Answer != "ok" || got.Score != 4 || len(got.Notes) != 1 {
		t.Fatalf("unexpected decoded value: %#v", got)
	}
}

func TestChatJSONRepairsOnce(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		defer request.Body.Close()
		var payload struct {
			ResponseFormat map[string]any `json:"response_format"`
			Messages       []Message      `json:"messages"`
		}
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			t.Errorf("decode request: %v", err)
		}
		if payload.ResponseFormat["type"] != "json_schema" {
			t.Errorf("response format = %v, want json_schema", payload.ResponseFormat["type"])
		}
		response.Header().Set("Content-Type", "application/json")
		if calls.Add(1) == 1 {
			_, _ = response.Write([]byte(`{"choices":[{"message":{"content":"not json"}}]}`))
			return
		}
		_, _ = response.Write([]byte(`{"choices":[{"message":{"content":"{\"answer\":\"repaired\",\"score\":5,\"notes\":[]}"}}]}`))
	}))
	defer server.Close()

	client, err := NewWithHTTPClient(Config{
		APIKey:     "test-key",
		BaseURL:    server.URL,
		Model:      "test-model",
		Timeout:    time.Second,
		MaxRetries: 0,
	}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	var answer structuredAnswer
	if err := client.ChatJSON(context.Background(), []Message{{Role: RoleUser, Content: "answer"}}, &answer); err != nil {
		t.Fatalf("ChatJSON: %v", err)
	}
	if answer.Answer != "repaired" || calls.Load() != 2 {
		t.Fatalf("answer=%#v calls=%d", answer, calls.Load())
	}
}

func TestChatJSONFallsBackOnceWhenSchemaIsUnsupported(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		defer request.Body.Close()
		var payload struct {
			ResponseFormat map[string]any `json:"response_format"`
			Messages       []Message      `json:"messages"`
		}
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			t.Errorf("decode request: %v", err)
		}
		call := calls.Add(1)
		response.Header().Set("Content-Type", "application/json")
		if call == 1 {
			if payload.ResponseFormat["type"] != "json_schema" {
				t.Errorf("first response format = %v", payload.ResponseFormat["type"])
			}
			response.WriteHeader(http.StatusBadRequest)
			_, _ = response.Write([]byte(`{"error":{"message":"response_format json_schema is unsupported"}}`))
			return
		}
		if payload.ResponseFormat["type"] != "json_object" {
			t.Errorf("fallback response format = %v", payload.ResponseFormat["type"])
		}
		if len(payload.Messages) == 0 || !strings.Contains(payload.Messages[len(payload.Messages)-1].Content, `"properties"`) {
			t.Errorf("fallback prompt does not contain the JSON schema: %#v", payload.Messages)
		}
		_, _ = response.Write([]byte(`{"choices":[{"message":{"content":"{\"answer\":\"fallback\",\"score\":4,\"notes\":[]}"}}]}`))
	}))
	defer server.Close()

	client, err := NewWithHTTPClient(Config{
		APIKey:     "test-key",
		BaseURL:    server.URL,
		Model:      "test-model",
		Timeout:    time.Second,
		MaxRetries: 0,
	}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	var answer structuredAnswer
	if err := client.ChatJSON(context.Background(), []Message{{Role: RoleUser, Content: "answer"}}, &answer); err != nil {
		t.Fatalf("ChatJSON: %v", err)
	}
	if answer.Answer != "fallback" || calls.Load() != 2 {
		t.Fatalf("answer=%#v calls=%d", answer, calls.Load())
	}
}

func TestChatJSONDeepSeekAutoUsesJSONObjectWithoutSchemaProbe(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		defer request.Body.Close()
		var payload struct {
			ResponseFormat map[string]any `json:"response_format"`
			Messages       []Message      `json:"messages"`
		}
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			t.Errorf("decode request: %v", err)
		}
		calls.Add(1)
		if payload.ResponseFormat["type"] != ResponseFormatJSONObject {
			t.Errorf("response format = %v, want %s", payload.ResponseFormat["type"], ResponseFormatJSONObject)
		}
		if len(payload.Messages) == 0 || !strings.Contains(payload.Messages[len(payload.Messages)-1].Content, `"additionalProperties":false`) {
			t.Errorf("json_object prompt does not contain strict schema: %#v", payload.Messages)
		}
		response.Header().Set("Content-Type", "application/json")
		_, _ = response.Write([]byte(`{"choices":[{"message":{"content":"{\"answer\":\"direct\",\"score\":5,\"notes\":[]}"}}]}`))
	}))
	defer server.Close()

	client, err := NewWithHTTPClient(Config{
		Provider: ProviderDeepSeek, APIKey: "test-key", BaseURL: server.URL,
		Model: "deepseek-test", Timeout: time.Second, MaxRetries: 0,
	}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	var answer structuredAnswer
	if err := client.ChatJSON(context.Background(), []Message{{Role: RoleUser, Content: "answer"}}, &answer); err != nil {
		t.Fatalf("ChatJSON: %v", err)
	}
	if answer.Answer != "direct" || calls.Load() != 1 {
		t.Fatalf("answer=%#v calls=%d, want one physical request", answer, calls.Load())
	}
}

func TestChatJSONRepairsInvalidCompatibilityResponse(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		defer request.Body.Close()
		var payload struct {
			ResponseFormat map[string]any `json:"response_format"`
		}
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			t.Errorf("decode request: %v", err)
		}
		call := calls.Add(1)
		response.Header().Set("Content-Type", "application/json")
		switch call {
		case 1:
			response.WriteHeader(http.StatusBadRequest)
			_, _ = response.Write([]byte(`{"error":{"message":"json_schema response_format is unsupported"}}`))
		case 2:
			if payload.ResponseFormat["type"] != "json_object" {
				t.Errorf("fallback response format = %v", payload.ResponseFormat["type"])
			}
			_, _ = response.Write([]byte(`{"choices":[{"message":{"content":"{\"answer\":\"truncated"}}]}`))
		default:
			if payload.ResponseFormat["type"] != "json_object" {
				t.Errorf("repair response format = %v", payload.ResponseFormat["type"])
			}
			_, _ = response.Write([]byte(`{"choices":[{"message":{"content":"{\"answer\":\"repaired fallback\",\"score\":4,\"notes\":[]}"}}]}`))
		}
	}))
	defer server.Close()

	client, err := NewWithHTTPClient(Config{
		APIKey: "test-key", BaseURL: server.URL, Model: "test-model", Timeout: time.Second, MaxRetries: 0,
	}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	var answer structuredAnswer
	if err := client.ChatJSON(context.Background(), []Message{{Role: RoleUser, Content: "answer"}}, &answer); err != nil {
		t.Fatalf("ChatJSON: %v", err)
	}
	if answer.Answer != "repaired fallback" || calls.Load() != 3 {
		t.Fatalf("answer=%#v calls=%d", answer, calls.Load())
	}
}

func TestChatJSONRetriesEmptyContentAndEmitsSafeUsageMetrics(t *testing.T) {
	t.Parallel()

	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		defer request.Body.Close()
		response.Header().Set("Content-Type", "application/json")
		if calls.Add(1) == 1 {
			_, _ = response.Write([]byte(`{"choices":[{"message":{"content":""}}],"usage":{"prompt_tokens":11,"completion_tokens":2,"total_tokens":13,"prompt_cache_hit_tokens":7,"prompt_cache_miss_tokens":4,"completion_tokens_details":{"reasoning_tokens":1}}}`))
			return
		}
		_, _ = response.Write([]byte(`{"choices":[{"message":{"content":"{\"answer\":\"ok\",\"score\":5,\"notes\":[]}"}}],"usage":{"prompt_tokens":12,"completion_tokens":8,"total_tokens":20}}`))
	}))
	defer server.Close()

	metrics := make([]CallMetrics, 0, 2)
	client, err := NewWithHTTPClient(Config{
		APIKey: "test-key", BaseURL: server.URL, Model: "test-model", Timeout: time.Second, MaxRetries: 1,
		RetryBaseWait: time.Millisecond,
		MetricsSink: func(item CallMetrics) {
			metrics = append(metrics, item)
		},
	}, server.Client())
	if err != nil {
		t.Fatal(err)
	}
	ctx := WithCallMetadata(context.Background(), "trace-safe", "assessor")
	var answer structuredAnswer
	if err := client.ChatJSON(ctx, []Message{{Role: RoleUser, Content: "SECRET_PROMPT"}}, &answer); err != nil {
		t.Fatalf("ChatJSON: %v", err)
	}
	if answer.Answer != "ok" || calls.Load() != 2 || len(metrics) != 2 {
		t.Fatalf("answer=%#v calls=%d metrics=%#v", answer, calls.Load(), metrics)
	}
	if metrics[0].Succeeded || metrics[0].ErrorKind != "empty_content" || metrics[0].Usage.TotalTokens != 13 {
		t.Fatalf("first metrics=%#v", metrics[0])
	}
	if !metrics[1].Succeeded || metrics[1].Usage.InputTokens != 12 || metrics[1].Usage.OutputTokens != 8 {
		t.Fatalf("second metrics=%#v", metrics[1])
	}
	if metrics[1].TraceID != "trace-safe" || metrics[1].AgentID != "assessor" || metrics[1].Model != "test-model" {
		t.Fatalf("correlation metrics=%#v", metrics[1])
	}
	encoded, err := json.Marshal(metrics)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded), "SECRET_PROMPT") {
		t.Fatalf("metrics leaked prompt: %s", encoded)
	}
}
