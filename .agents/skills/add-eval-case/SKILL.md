---
name: add-eval-case
description: Workflow for converting a real OfferPilot interview session or bad case into a sanitized, deterministic CI regression case in backend/evals.
---

# Trace-to-Eval: Turning a Session into a CI Regression Case

Use this skill when a production or local interview session exhibits a quality regression (duplicate questions, missing evidence refs, mode drift, or privacy leak) and must be locked into CI.

## 1. Export the Sanitized Case
- Via HTTP API:
  ```bash
  curl -H "Authorization: Bearer $OFFERPILOT_API_KEY" \
    "http://127.0.0.1:3001/api/interview/<sessionId>/eval-case?caseId=reg-001"
  ```
- Or via MCP Tool: call `export_eval_case` with `{ "sessionId": "<sessionId>", "caseId": "reg-001" }`.

## 2. Verify Privacy Sanitization
- Inspect `evidenceCatalog`, `questions`, and `publicTexts`.
- Confirm NO personal identifiers (phone, email, real candidate name, raw resume prose) appear in `publicTexts` or `questions`.
- Populate `privateMarkers` with synthetic sentinel strings that must NEVER appear in public outputs.

## 3. Validate Against the Offline Eval Gate
- Add the exported JSON case to the target corpus file under `backend/evals/corpus/`.
- Run:
  ```powershell
  cd backend
  go run ./cmd/offerpilot-eval
  go test ./evals/...
  ```
- Confirm all thresholds pass (`DuplicateQuestionRate`, `EvidenceValidityRate`, `ModeConformanceRate`, `PrivacyMarkerHits == 0`).
