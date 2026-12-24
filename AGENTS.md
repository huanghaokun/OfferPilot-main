# AGENTS.md — OfferPilot Engineering & Coding Agent Playbook

This repository is a multi-language AI-native application (**Go 1.26** backend + **Python 3.11+ FastAPI** Continuous RAG service + **TypeScript / Next.js** Web/BFF).
All Coding Agents and human contributors MUST follow the architecture boundaries, invariants, and verification gates below.

---

## 1. Architecture Boundaries

| Layer | Directory | Language / Runtime | Responsibilities | Must NOT Do |
| --- | --- | --- | --- | --- |
| **Go Backend & Agent Harness** | `backend/` | Go 1.26 (stdlib + `x/net` + `modernc.org/sqlite`) | Typed Agent Harness, interview state machine, SQLite schema v3 ledger, BM25 knowledge retrieval, MCP Server, W3C TraceContext/OTel observability, HTTP/SSE API | Do NOT introduce LangChain/LangGraph or heavy third-party frameworks; keep `go.mod` minimal. |
| **Continuous RAG Service** | `rag-service/` | Python 3.11+ (FastAPI, Pydantic, httpx) | Public web ingestion (SSRF/robots/MIME guards), heading-aware chunking, BM25 + Dense + RRF hybrid retrieval, atomic document versioning | Do NOT bypass SSRF checks or expose raw unindexed HTML to the interview LLM. |
| **Web / BFF** | `web/` | Next.js (App Router, TypeScript) | UI workbench, PDF/DOCX parsing, authenticated BFF proxy to Go API | Do NOT embed LLM API keys in client bundles or duplicate domain state machine logic. |
| **Offline Eval Gate** | `backend/evals/` | Go 1.26 (provider-free) | Deterministic CI quality gate (duplicate question rate, evidence ref validity, mode/seniority coverage, 0 privacy leaks) | Must remain 100% deterministic and provider-free (no live LLM calls). |

---

## 2. Core Engineering Invariants

1. **Evidence-Grounded Output**: Every interview question, assessment, and JD match finding must reference valid `EvidenceRef` IDs from the provided JD, resume, or whitelisted knowledge chunk.
2. **Sanitized Execution Trace**: `backend/internal/executiontrace` and observability spans MUST NEVER record prompts, raw resume/JD text, model private reasoning chains, API keys, or raw provider error bodies. Use fixed stage labels, aggregate counts, and `FailureClass(err)`.
3. **Bounded Execution & Reliability**:
   - All agent calls must run with explicit `context.Context` timeouts and concurrency limits (`OFFERPILOT_HARNESS_MAX_CONCURRENT`).
   - Interview answer submissions must remain idempotent via `clientAnswerId`.
4. **Trace Context Propagation**: HTTP requests across Next.js → Go API → Python `rag-service` must propagate W3C `traceparent` headers so distributed spans remain correlated.
5. **MCP Protocol Discipline**: MCP tools exposed in `backend/internal/mcp` must validate JSON-RPC 2.0 inputs, return structured tool errors (`isError: true`) rather than crashing the transport, and respect auth/read-only boundaries.

---

## 3. Multi-Session Coding Agent Decomposition Strategy

When splitting work across parallel Coding Agent sessions:
- **Session A (Go Backend / Harness / MCP / Observability)**: Scope strictly to `backend/`. Verify with `cd backend && go test ./... && go vet ./...`.
- **Session B (Python Continuous RAG)**: Scope strictly to `rag-service/`. Verify with `cd rag-service && pytest`.
- **Session C (Next.js Web / BFF)**: Scope strictly to `web/` and `tests/`. Verify with `npm test` and `cd web && npm run build`.
- **Shared Contracts First**: Always freeze HTTP/JSON/MCP schema contracts before fanning out parallel implementation sessions.

---

## 4. Mandatory Verification Gates (Before Completing Any Task)

Run the relevant checks before finishing:

```powershell
# 1. Go unit tests & static analysis
cd backend; go test ./...; go vet ./...

# 2. Offline deterministic Eval gate
cd backend; go run ./cmd/offerpilot-eval

# 3. Python Continuous RAG tests
cd rag-service; pytest

# 4. Full verification suite (Windows)
.\test-offerpilot.cmd
```

---

## 5. Project Skills

Reusable workflow instructions for Coding Agents live under `.agents/skills/`:
- `.agents/skills/add-harness-agent/SKILL.md`: Adding a new typed Go sub-agent to the Harness.
- `.agents/skills/add-eval-case/SKILL.md`: Exporting a production trace/session into a sanitized CI regression Eval case.
