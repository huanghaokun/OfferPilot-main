package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"offerpilot/backend/internal/interview"
	"offerpilot/backend/internal/jobmatch"
	"offerpilot/backend/internal/knowledge"
	"offerpilot/backend/internal/observability"
)

type KnowledgeSearcher interface {
	Len() int
	Search(query string, limit int) []knowledge.Entry
}

type ResumeMatcher interface {
	Match(context.Context, jobmatch.Request) (jobmatch.Result, error)
}

type EvalCaseExporter interface {
	ExportEvalCase(context.Context, string, interview.EvalExportOptions) (interview.EvalExportResult, error)
}

type OfferPilotDependencies struct {
	Knowledge     KnowledgeSearcher
	Matcher       ResumeMatcher
	EvalExporter  EvalCaseExporter
	Observability *observability.Recorder
}

// RegisterOfferPilotCapabilities binds OfferPilot's core tools and resources to
// an MCP Server so IDE Coding Agents (Cursor, Claude Code, Antigravity) can
// invoke them over stdio or HTTP.
func RegisterOfferPilotCapabilities(s *Server, deps OfferPilotDependencies) error {
	if deps.Knowledge != nil {
		if err := s.RegisterTool(ToolDefinition{
			Name:        "search_knowledge",
			Description: "BM25 lexical search over OfferPilot's interview knowledge base, returning evidence-backed question entries.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"query": map[string]any{"type": "string", "description": "Search query (e.g., 'Go goroutine leak', 'RAG hybrid retrieval')"},
					"limit": map[string]any{"type": "integer", "description": "Maximum number of hits (1-20, default 5)"},
				},
				"required": []string{"query"},
			},
		}, func(_ context.Context, raw json.RawMessage) (any, error) {
			var args struct {
				Query string `json:"query"`
				Limit int    `json:"limit"`
			}
			if err := json.Unmarshal(raw, &args); err != nil {
				return nil, fmt.Errorf("invalid arguments: %w", err)
			}
			if strings.TrimSpace(args.Query) == "" {
				return nil, errors.New("query is required")
			}
			if args.Limit <= 0 {
				args.Limit = 5
			}
			if args.Limit > 20 {
				args.Limit = 20
			}
			hits := deps.Knowledge.Search(args.Query, args.Limit)
			return map[string]any{
				"query": args.Query,
				"count": len(hits),
				"hits":  hits,
			}, nil
		}); err != nil {
			return err
		}

		if err := s.RegisterResource(ResourceDefinition{
			URI:         "offerpilot://knowledge/stats",
			Name:        "OfferPilot Knowledge Base Stats",
			Description: "Live count of indexed Markdown interview knowledge entries.",
			MimeType:    "application/json",
		}, func(_ context.Context) (string, error) {
			data, err := json.MarshalIndent(map[string]any{
				"indexedEntries": deps.Knowledge.Len(),
			}, "", "  ")
			return string(data), err
		}); err != nil {
			return err
		}
	}

	if deps.Matcher != nil {
		if err := s.RegisterTool(ToolDefinition{
			Name:        "match_resume_jd",
			Description: "Run OfferPilot's evidence-weighted resume_matcher Harness Agent to evaluate JD-to-resume fit and skill gaps.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"jd":     map[string]any{"type": "string", "description": "Target job description text"},
					"resume": map[string]any{"type": "string", "description": "Candidate resume text"},
				},
				"required": []string{"jd", "resume"},
			},
		}, func(ctx context.Context, raw json.RawMessage) (any, error) {
			var args struct {
				JD     string `json:"jd"`
				Resume string `json:"resume"`
			}
			if err := json.Unmarshal(raw, &args); err != nil {
				return nil, fmt.Errorf("invalid arguments: %w", err)
			}
			if strings.TrimSpace(args.JD) == "" || strings.TrimSpace(args.Resume) == "" {
				return nil, errors.New("both jd and resume are required")
			}
			return deps.Matcher.Match(ctx, jobmatch.Request{
				JD:     args.JD,
				Resume: args.Resume,
			})
		}); err != nil {
			return err
		}
	}

	if deps.EvalExporter != nil {
		if err := s.RegisterTool(ToolDefinition{
			Name:        "export_eval_case",
			Description: "Trace-to-Eval: export a recorded OfferPilot interview session as a PII-redacted regression eval case and run the offline Eval gate.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"interviewId": map[string]any{"type": "string", "description": "Recorded interview session ID"},
					"caseId":      map[string]any{"type": "string", "description": "Optional target eval case ID"},
					"mode":        map[string]any{"type": "string", "description": "Optional mode override (knowledge|projects|mixed)"},
					"seniority":   map[string]any{"type": "string", "description": "Optional seniority override (junior|mid|senior)"},
				},
				"required": []string{"interviewId"},
			},
		}, func(ctx context.Context, raw json.RawMessage) (any, error) {
			var args struct {
				InterviewID string `json:"interviewId"`
				CaseID      string `json:"caseId"`
				Mode        string `json:"mode"`
				Seniority   string `json:"seniority"`
			}
			if err := json.Unmarshal(raw, &args); err != nil {
				return nil, fmt.Errorf("invalid arguments: %w", err)
			}
			if strings.TrimSpace(args.InterviewID) == "" {
				return nil, errors.New("interviewId is required")
			}
			return deps.EvalExporter.ExportEvalCase(ctx, args.InterviewID, interview.EvalExportOptions{
				CaseID:    args.CaseID,
				Mode:      args.Mode,
				Seniority: args.Seniority,
			})
		}); err != nil {
			return err
		}
	}

	if deps.Observability != nil {
		if err := s.RegisterTool(ToolDefinition{
			Name:        "list_recent_traces",
			Description: "Inspect recent sanitized W3C TraceContext / OpenTelemetry spans recorded by OfferPilot.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"limit":   map[string]any{"type": "integer", "description": "Maximum spans to return (default 20)"},
					"traceId": map[string]any{"type": "string", "description": "Optional 32-hex W3C trace ID filter"},
				},
			},
		}, func(_ context.Context, raw json.RawMessage) (any, error) {
			var args struct {
				Limit   int    `json:"limit"`
				TraceID string `json:"traceId"`
			}
			if len(raw) > 0 {
				_ = json.Unmarshal(raw, &args)
			}
			if args.Limit <= 0 {
				args.Limit = 20
			}
			spans := deps.Observability.Snapshot(args.Limit, args.TraceID)
			return map[string]any{
				"service": deps.Observability.ServiceName(),
				"count":   len(spans),
				"spans":   spans,
			}, nil
		}); err != nil {
			return err
		}

		if err := s.RegisterResource(ResourceDefinition{
			URI:         "offerpilot://observability/traces",
			Name:        "OfferPilot Recent Execution Spans",
			Description: "Recent sanitized W3C/OTel spans recorded in the Go backend.",
			MimeType:    "application/json",
		}, func(_ context.Context) (string, error) {
			spans := deps.Observability.Snapshot(50, "")
			data, err := json.MarshalIndent(map[string]any{
				"service": deps.Observability.ServiceName(),
				"count":   len(spans),
				"spans":   spans,
			}, "", "  ")
			return string(data), err
		}); err != nil {
			return err
		}
	}

	return nil
}
