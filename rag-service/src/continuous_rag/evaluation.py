from __future__ import annotations

import math
from datetime import UTC, datetime
from pathlib import Path
from typing import Literal

from pydantic import TypeAdapter

from .models import EvalCase, EvalCaseResult, EvalReport
from .database import Database
from .retrieval import HybridRetriever


async def evaluate_retrieval(
    retriever: HybridRetriever,
    corpus_path: Path,
    *,
    top_k: int = 5,
    source_ids: list[str] | None = None,
    mode: Literal["bm25", "dense", "hybrid"] = "hybrid",
    allow_draft: bool = False,
) -> EvalReport:
    cases = TypeAdapter(list[EvalCase]).validate_json(corpus_path.read_text(encoding="utf-8"))
    if not allow_draft:
        cases = [case for case in cases if case.review_status == "human_verified"]
    if not cases:
        raise ValueError("evaluation corpus has no human_verified cases; pass allow_draft for exploration")
    results: list[EvalCaseResult] = []
    for case in cases:
        hits = await retriever.search(
            case.query, top_k=top_k, source_ids=source_ids or [], mode=mode
        )
        relevant = {value.casefold() for value in case.relevant_headings}
        required_keywords = [value.casefold() for value in case.required_keywords]
        allowed_sources = {value.casefold() for value in case.source_urls}
        ranks = []
        for index, hit in enumerate(hits, start=1):
            content = f"{hit.heading}\n{hit.text}".casefold()
            heading_matches = any(expected in hit.heading.casefold() or expected in content for expected in relevant)
            keywords_match = all(keyword in content for keyword in required_keywords)
            source_matches = not allowed_sources or hit.source_url.casefold() in allowed_sources
            if heading_matches and keywords_match and source_matches:
                ranks.append(index)
        first_rank = min(ranks) if ranks else None
        reciprocal_rank = 1 / first_rank if first_rank else 0.0
        dcg = sum(1 / math.log2(rank + 1) for rank in ranks)
        ideal_count = min(len(relevant), top_k)
        ideal_dcg = sum(1 / math.log2(rank + 1) for rank in range(1, ideal_count + 1))
        ndcg = dcg / ideal_dcg if ideal_dcg else 0.0
        results.append(
            EvalCaseResult(
                id=case.id,
                hit=bool(ranks),
                reciprocal_rank=round(reciprocal_rank, 6),
                ndcg=round(min(ndcg, 1.0), 6),
                first_relevant_rank=first_rank,
                returned_headings=[hit.heading for hit in hits],
            )
        )
    count = len(results)
    return EvalReport(
        case_count=count,
        top_k=top_k,
        recall_at_k=round(sum(item.hit for item in results) / count, 6) if count else 0.0,
        mrr_at_k=round(sum(item.reciprocal_rank for item in results) / count, 6) if count else 0.0,
        ndcg_at_k=round(sum(item.ndcg for item in results) / count, 6) if count else 0.0,
        cases=results,
        metadata={
            "corpus": str(corpus_path),
            "retrieval_mode": mode,
            "includes_drafts": allow_draft,
            "review_status_counts": {
                "human_verified": sum(case.review_status == "human_verified" for case in cases),
                "draft": sum(case.review_status == "draft" for case in cases),
            },
            "evaluated_at": datetime.now(UTC).isoformat(),
            "note": "Recall is binary query-level hit rate; relevance requires the labeled heading and keywords.",
        },
    )


def validate_eval_corpus(database: Database, corpus_path: Path) -> dict[str, object]:
    cases = TypeAdapter(list[EvalCase]).validate_json(corpus_path.read_text(encoding="utf-8"))
    ids = [case.id for case in cases]
    queries = [case.query for case in cases]
    rows = database.current_chunks()
    missing_labels: list[str] = []
    for case in cases:
        sources = {value.casefold() for value in case.source_urls}
        headings = {value.casefold() for value in case.relevant_headings}
        matched = any(
            (not sources or row["canonical_url"].casefold() in sources)
            and any(heading in row["heading"].casefold() for heading in headings)
            for row in rows
        )
        if not matched:
            missing_labels.append(case.id)
    return {
        "case_count": len(cases),
        "unique_id_count": len(set(ids)),
        "unique_query_count": len(set(queries)),
        "duplicate_ids": sorted({value for value in ids if ids.count(value) > 1}),
        "duplicate_queries": sorted({value for value in queries if queries.count(value) > 1}),
        "missing_label_cases": missing_labels,
        "categories": {
            category: sum(case.category == category for case in cases)
            for category in sorted({case.category for case in cases})
        },
        "review_statuses": {
            status: sum(case.review_status == status for case in cases)
            for status in ("draft", "human_verified")
        },
    }

