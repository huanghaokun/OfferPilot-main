---
name: add-harness-agent
description: Step-by-step playbook for adding a new typed sub-agent to OfferPilot's Go Agent Harness with bounded execution, sanitized tracing, and deterministic unit tests.
---

# Adding a Typed Go Harness Agent

Use this skill whenever adding a new AI capability (e.g., code reviewer, mock interviewer, resume matcher) under `backend/internal/`.

## 1. Design the Typed Contract First
- Create a dedicated package under `backend/internal/<feature>/`.
- Define explicit `Request` and `Result` structs with JSON tags.
- Avoid `map[string]any` for core outputs; enforce schema validation right after LLM JSON decoding.

## 2. Register with `harness.Runtime`
- Follow the pattern in `backend/internal/harness/interview_agent.go` or `backend/internal/jobmatch/`.
- Always pass a bounded `context.Context` timeout from `config`/env vars.
- Never bypass `harness.Runtime` concurrency limits.

## 3. Emit Sanitized Execution Trace & Observability Spans
- Wrap major phases with `executiontrace.Start(ctx, stage, label, agentID)` and `defer span.End(err, safeDetail)`.
- **Privacy rule**: `safeDetail` may only contain fixed enum decisions or numeric counts (e.g., `"matched=4,gaps=2"`). NEVER include prompts, resume text, JD text, or raw model output.

## 4. Wire HTTP / MCP Surface
- Add an interface to `httpapi.Dependencies` in `backend/internal/httpapi/server.go`.
- Enforce request body size limits and Bearer auth middleware.
- If the capability is useful to IDE Coding Agents, register a corresponding tool in `backend/internal/mcp/`.

## 5. Verification Checklist
- [ ] Unit tests with a fake/stub `llm.Client` covering happy path, malformed JSON, timeout, and cancellation.
- [ ] `cd backend && go test ./... && go vet ./...` passes with 0 warnings.
- [ ] `cd backend && go run ./cmd/offerpilot-eval` still passes 100%.
