from __future__ import annotations

import json
from pathlib import Path
from typing import Any

from .knowledge_registry import _evidence_quality, _same_boundary, extract_candidate, is_learning_chunk


def evaluate_knowledge_governance(corpus_path: Path) -> dict[str, Any]:
    cases = json.loads(corpus_path.read_text(encoding="utf-8"))
    verified = [case for case in cases if case.get("review_status") == "human_verified"]
    if not verified:
        raise ValueError("knowledge governance corpus has no human_verified cases")
    results: list[dict[str, Any]] = []
    for case in verified:
        kind = case["kind"]
        passed = False
        actual: dict[str, Any] = {}
        if kind == "extraction":
            draft = extract_candidate(case["chunk"])
            actual = {
                "title": draft.canonical_title if draft else None,
                "source_kind": draft.source_kind if draft else None,
                "publishable": bool(draft and draft.source_kind != "interview_experience" and is_learning_chunk(case["chunk"]) and _evidence_quality(case["chunk"]["text"]) >= 0.45),
            }
            expected = case["expected"]
            passed = all(actual.get(key) == value for key, value in expected.items())
        elif kind == "dedup":
            left = extract_candidate(case["left"])
            right = extract_candidate(case["right"])
            if left is None or right is None:
                relation = "invalid"
            elif left.normalized_key == right.normalized_key:
                relation = "same"
            elif _same_boundary(left, {
                "canonical_title": right.canonical_title,
                "key_concepts_json": json.dumps(right.key_concepts, ensure_ascii=False),
            }):
                relation = "candidate_match"
            elif set(left.key_concepts) & set(right.key_concepts):
                relation = "related"
            else:
                relation = "different"
            actual = {"relation": relation}
            passed = relation == case["expected_relation"]
        else:
            actual = {"error": f"unsupported kind: {kind}"}
        results.append({"id": case["id"], "kind": kind, "passed": passed, "actual": actual})
    passed_count = sum(result["passed"] for result in results)
    return {
        "corpus": str(corpus_path),
        "caseCount": len(results),
        "passedCount": passed_count,
        "accuracy": round(passed_count / len(results), 6),
        "passed": passed_count == len(results),
        "cases": results,
    }
