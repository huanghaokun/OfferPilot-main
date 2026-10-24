// Package llm provides the small OpenAI-compatible model boundary used by the
// harness.  It deliberately exposes an interface so the runtime is testable
// without a network connection or provider SDK.
package llm

import (
	"context"
	"time"
)

type Role string

const (
	RoleSystem    Role = "system"
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
)

type Message struct {
	Role    Role   `json:"role"`
	Content string `json:"content"`
}

// StructuredClient is the only model capability required by the harness.
type StructuredClient interface {
	ChatJSON(ctx context.Context, messages []Message, out any) error
}

type ImageInput struct {
	URL    string
	Detail string
}

type StructuredVisionClient interface {
	ChatJSONWithImages(ctx context.Context, messages []Message, images []ImageInput, out any) error
}

// Usage is the provider-reported token consumption for one physical model
// request. It intentionally contains counts only, never prompt or output text.
type Usage struct {
	InputTokens          int
	OutputTokens         int
	TotalTokens          int
	CacheHitInputTokens  int
	CacheMissInputTokens int
	ReasoningTokens      int
}

// CallMetrics describes one physical provider request. A single logical
// ChatJSON call may emit multiple records because of network retries, response
// format fallback, or bounded JSON repair.
type CallMetrics struct {
	TraceID        string
	AgentID        string
	Provider       string
	Model          string
	ResponseFormat string
	Attempt        int
	Duration       time.Duration
	Usage          Usage
	Succeeded      bool
	ErrorKind      string
}

type callMetadata struct {
	traceID string
	agentID string
}

type callMetadataKey struct{}

// WithCallMetadata associates safe correlation identifiers with downstream
// model metrics without exposing prompt or candidate content.
func WithCallMetadata(ctx context.Context, traceID, agentID string) context.Context {
	if ctx == nil {
		ctx = context.Background()
	}
	return context.WithValue(ctx, callMetadataKey{}, callMetadata{traceID: traceID, agentID: agentID})
}

func metadataFromContext(ctx context.Context) callMetadata {
	if ctx == nil {
		return callMetadata{}
	}
	metadata, _ := ctx.Value(callMetadataKey{}).(callMetadata)
	return metadata
}
