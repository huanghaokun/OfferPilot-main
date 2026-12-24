"""Corrective RAG (CRAG) confidence gating and bilingual query expansion.

Implements a three-tier retrieval evaluator inspired by Corrective Retrieval
Augmented Generation (Yan et al., 2024):
  - CORRECT:   High lexical + vector alignment -> pass top-K hits directly.
  - AMBIGUOUS: Borderline confidence (e.g., short or cross-lingual query) ->
               trigger deterministic bilingual technical query expansion and
               merge primary + expanded candidates via RRF.
  - INCORRECT: Confidence below rejection floor -> reject noisy chunks to
               prevent context pollution and downstream LLM hallucination.
"""
from __future__ import annotations

from dataclasses import dataclass
from typing import Literal, Sequence

from .embeddings import tokenize
from .models import RetrievalHit
from .retrieval import HybridRetriever

CRAGVerdict = Literal["correct", "ambiguous", "incorrect"]
CRAGAction = Literal["pass", "expanded", "rejected"]

# Bilingual technical synonym map for deterministic cross-lingual expansion.
_TECHNICAL_SYNONYMS: dict[str, tuple[str, ...]] = {
    "分块": ("chunking", "chunk_size", "overlap", "切片"),
    "切片": ("分块", "chunking", "chunk_size", "overlap"),
    "流式": ("SSE", "streaming", "EventSource", "text/event-stream"),
    "断线": ("重连", "reconnect", "Last-Event-ID", "heartbeat"),
    "重连": ("断线", "SSE", "Last-Event-ID", "heartbeat"),
    "幻觉": ("hallucination", "citation", "grounding", "证据"),
    "评估": ("evaluation", "Recall", "MRR", "NDCG", "LLM-as-Judge"),
    "评测": ("evaluation", "Recall", "MRR", "NDCG", "LLM-as-Judge"),
    "记忆": ("memory", "context window", "上下文", "压缩"),
    "上下文": ("context", "window", "token", "裁剪", "isolation"),
    "隔离": ("isolation", "context", "sandbox", "multi-agent"),
    "多智能体": ("multi-agent", "orchestration", "编排", "子代理"),
    "工具": ("tool calling", "function calling", "schema", "MCP"),
    "循环": ("ReAct", "loop", "Thought", "Action", "Observation"),
    "错误": ("error handling", "retry", "fallback", "容错", "降级"),
    "容错": ("fault tolerance", "retry", "timeout", "降级", "熔断"),
    "温度": ("temperature", "sampling", "top_p", "采样"),
    "采样": ("sampling", "temperature", "top_p", "top_k"),
    "检索": ("retrieval", "BM25", "dense", "RRF", "hybrid"),
    "重排": ("rerank", "reranking", "RRF", "cross-encoder"),
    "提示词": ("prompt", "prompt engineering", "few-shot", "CoT"),
    "编排": ("orchestration", "harness", "workflow", "multi-agent"),
    "chunk": ("分块", "切片", "overlap", "边界"),
    "sse": ("流式", "Server-Sent Events", "WebSocket", "heartbeat"),
    "react": ("推理", "行动", "loop", "Thought", "Action"),
    "reasoning": ("ReAct", "Thought", "Action", "Observation", "loop"),
    "rag": ("检索", "分块", "召回", "Recall", "MRR"),
    "harness": ("运行时", "编排", "并发", "边界", "容错"),
}


def expand_query(query: str) -> str:
    """Deterministically expands short or cross-lingual technical queries."""
    lowered = query.casefold()
    additions: list[str] = []
    seen = set(tokenize(query))
    for trigger, terms in _TECHNICAL_SYNONYMS.items():
        if trigger in lowered:
            for term in terms:
                if term.casefold() not in seen:
                    additions.append(term)
                    seen.add(term.casefold())
    if not additions:
        return query
    return f"{query} {' '.join(additions[:8])}"


def _meaningful_terms(text: str) -> set[str]:
    """Extracts discriminative terms (ASCII words len>=2 + CJK bigrams len>=2).

    Filters out 1-character CJK tokens (e.g. '的', '是', '在', '了') which
    otherwise match almost any large Chinese corpus and inflate confidence on
    out-of-domain queries.
    """
    terms = {tok for tok in tokenize(text) if len(tok) >= 2}
    if not terms:
        terms = set(tokenize(text))
    return terms


def score_confidence(query: str, hits: Sequence[RetrievalHit]) -> float:
    """Computes a bounded [0, 1] relevance confidence score from top hits.

    Uses discriminative multi-character terms (ASCII words + CJK bigrams) to
    compute lexical coverage alongside normalized BM25 and dense cosine signals,
    preventing single-character CJK overlap from passing out-of-domain queries.
    """
    if not hits:
        return 0.0
    top = hits[0]
    query_terms = _meaningful_terms(query)
    doc_terms = _meaningful_terms(f"{top.title} {top.heading} {top.text}")
    matched_terms = query_terms & doc_terms
    coverage = len(matched_terms) / max(1, len(query_terms))
    # Require at least one meaningful bigram/word hit; otherwise cap confidence sharply.
    if not matched_terms:
        return round(0.10 * max(0.0, min(1.0, top.dense_score)), 6)
    bm25_norm = top.bm25_score / (top.bm25_score + 12.0) if top.bm25_score > 0 else 0.0
    dense_pos = max(0.0, min(1.0, top.dense_score))
    return round(0.55 * coverage + 0.30 * bm25_norm + 0.15 * dense_pos, 6)


@dataclass(slots=True)
class CRAGResult:
    verdict: CRAGVerdict
    action: CRAGAction
    confidence: float
    expanded_query: str | None
    hits: list[RetrievalHit]


class CRAGRetriever:
    """Corrective RAG wrapper adding confidence gating and query expansion."""

    def __init__(
        self,
        retriever: HybridRetriever,
        *,
        correct_threshold: float = 0.45,
        reject_threshold: float = 0.25,
        rrf_k: int = 60,
    ) -> None:
        self.retriever = retriever
        self.correct_threshold = correct_threshold
        self.reject_threshold = reject_threshold
        self.rrf_k = rrf_k

    async def search(
        self,
        query: str,
        *,
        top_k: int = 5,
        source_ids: Sequence[str] = (),
    ) -> CRAGResult:
        primary_hits = await self.retriever.search(
            query, top_k=top_k, source_ids=source_ids, mode="hybrid", fusion="rrf"
        )
        primary_conf = score_confidence(query, primary_hits)

        if primary_conf >= self.correct_threshold:
            return CRAGResult(
                verdict="correct",
                action="pass",
                confidence=primary_conf,
                expanded_query=None,
                hits=primary_hits,
            )

        expanded = expand_query(query)
        if expanded != query:
            expanded_hits = await self.retriever.search(
                expanded, top_k=top_k, source_ids=source_ids, mode="hybrid", fusion="rrf"
            )
            merged = _merge_rrf(primary_hits, expanded_hits, top_k=top_k, rrf_k=self.rrf_k)
            expanded_conf = max(
                score_confidence(query, merged),
                0.90 * score_confidence(expanded, expanded_hits),
            )
            if expanded_conf >= self.reject_threshold:
                return CRAGResult(
                    verdict="ambiguous",
                    action="expanded",
                    confidence=round(expanded_conf, 6),
                    expanded_query=expanded,
                    hits=merged,
                )
            return CRAGResult(
                verdict="incorrect",
                action="rejected",
                confidence=round(expanded_conf, 6),
                expanded_query=expanded,
                hits=[],
            )

        if primary_conf < self.reject_threshold:
            return CRAGResult(
                verdict="incorrect",
                action="rejected",
                confidence=primary_conf,
                expanded_query=None,
                hits=[],
            )

        return CRAGResult(
            verdict="ambiguous",
            action="pass",
            confidence=primary_conf,
            expanded_query=None,
            hits=primary_hits,
        )


def _merge_rrf(
    primary: Sequence[RetrievalHit],
    secondary: Sequence[RetrievalHit],
    *,
    top_k: int,
    rrf_k: int,
) -> list[RetrievalHit]:
    scores: dict[str, float] = {}
    by_id: dict[str, RetrievalHit] = {}
    for rank, hit in enumerate(primary, start=1):
        scores[hit.chunk_id] = scores.get(hit.chunk_id, 0.0) + 1.0 / (rrf_k + rank)
        by_id[hit.chunk_id] = hit
    for rank, hit in enumerate(secondary, start=1):
        # Slightly favor expanded retrieval when primary confidence was ambiguous
        scores[hit.chunk_id] = scores.get(hit.chunk_id, 0.0) + 1.15 / (rrf_k + rank)
        existing = by_id.get(hit.chunk_id)
        if existing is None or hit.bm25_score > existing.bm25_score:
            by_id[hit.chunk_id] = hit
    ordered_ids = sorted(scores.keys(), key=lambda cid: (scores[cid], cid), reverse=True)[:top_k]
    return [by_id[cid] for cid in ordered_ids]
