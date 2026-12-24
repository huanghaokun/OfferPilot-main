from __future__ import annotations

import math
from collections import Counter, defaultdict
from dataclasses import dataclass
from typing import Any, Literal, Sequence

from .database import Database
from .embeddings import Embedder, cosine_similarity, tokenize
from .models import RetrievalHit


@dataclass(slots=True)
class _Scored:
    row: dict[str, Any]
    bm25_score: float = 0.0
    dense_score: float = 0.0
    bm25_rank: int | None = None
    dense_rank: int | None = None
    rrf_score: float = 0.0
    rerank_score: float = 0.0


@dataclass(slots=True)
class _IndexSnapshot:
    fingerprint: tuple[tuple[str, str, int, str], ...]
    rows: list[dict[str, Any]]
    inverted_bm25: dict[str, list[tuple[int, float]]]
    heading_token_sets: list[frozenset[str]]
    text_token_sets: list[frozenset[str]]
    unit_vectors: list[tuple[float, ...]]
    embedding_models: frozenset[str]


def _normalize_vector(vector: Sequence[float]) -> tuple[float, ...]:
    norm = math.sqrt(sum(v * v for v in vector))
    if norm == 0.0:
        return tuple(0.0 for _ in vector)
    inv = 1.0 / norm
    return tuple(v * inv for v in vector)


_sumprod = getattr(math, "sumprod", None)


def _dot(a: Sequence[float], b: Sequence[float]) -> float:
    if _sumprod is not None:
        return _sumprod(a, b)
    return sum(x * y for x, y in zip(a, b))


def _build_snapshot(
    fingerprint: tuple[tuple[str, str, int, str], ...],
    rows: list[dict[str, Any]],
    *,
    k1: float = 1.5,
    b: float = 0.75,
) -> _IndexSnapshot:
    doc_count = len(rows)
    heading_sets: list[frozenset[str]] = []
    text_sets: list[frozenset[str]] = []
    doc_term_freqs: list[Counter[str]] = []
    doc_lengths: list[int] = []
    df: Counter[str] = Counter()
    unit_vectors: list[tuple[float, ...]] = []
    models: set[str] = set()

    for row in rows:
        h_tokens = tokenize(row["heading"])
        t_tokens = tokenize(row["text"])
        heading_sets.append(frozenset(h_tokens))
        text_sets.append(frozenset(t_tokens))
        combined = h_tokens + t_tokens
        doc_lengths.append(len(combined))
        tf = Counter(combined)
        doc_term_freqs.append(tf)
        df.update(tf.keys())
        unit_vectors.append(_normalize_vector(row["embedding"]))
        models.add(row["embedding_model"])

    avg_len = (sum(doc_lengths) / doc_count) if doc_count else 1.0
    if avg_len == 0.0:
        avg_len = 1.0

    inverted: dict[str, list[tuple[int, float]]] = defaultdict(list)
    for idx, tf in enumerate(doc_term_freqs):
        dl = doc_lengths[idx]
        norm_factor = k1 * (1.0 - b + b * dl / avg_len)
        for term, freq in tf.items():
            term_df = df[term]
            idf = math.log(1.0 + (doc_count - term_df + 0.5) / (term_df + 0.5))
            weight = idf * freq * (k1 + 1.0) / (freq + norm_factor)
            inverted[term].append((idx, weight))

    return _IndexSnapshot(
        fingerprint=fingerprint,
        rows=rows,
        inverted_bm25=dict(inverted),
        heading_token_sets=heading_sets,
        text_token_sets=text_sets,
        unit_vectors=unit_vectors,
        embedding_models=frozenset(models),
    )


class HybridRetriever:
    def __init__(
        self,
        database: Database,
        embedder: Embedder,
        *,
        rrf_k: int = 60,
        enable_cache: bool = True,
    ) -> None:
        self.database = database
        self.embedder = embedder
        self.rrf_k = rrf_k
        self.enable_cache = enable_cache
        self._snapshots: dict[tuple[str, ...], _IndexSnapshot] = {}
        self.cache_hits = 0
        self.cache_misses = 0
        self.full_db_loads = 0

    def invalidate_cache(self) -> None:
        self._snapshots.clear()

    def _get_snapshot(self, source_ids: Sequence[str]) -> _IndexSnapshot | None:
        scope_key = tuple(sorted(set(source_ids)))
        fingerprint = self.database.current_version_fingerprint(scope_key)
        if not fingerprint:
            self._snapshots.pop(scope_key, None)
            return None
        cached = self._snapshots.get(scope_key)
        if cached is not None and cached.fingerprint == fingerprint:
            self.cache_hits += 1
            return cached
        self.cache_misses += 1
        self.full_db_loads += 1
        rows = self.database.current_chunks(scope_key)
        if not rows:
            self._snapshots.pop(scope_key, None)
            return None
        snapshot = _build_snapshot(fingerprint, rows)
        self._snapshots[scope_key] = snapshot
        return snapshot

    async def search(
        self,
        query: str,
        *,
        top_k: int = 5,
        source_ids: Sequence[str] = (),
        mode: Literal["bm25", "dense", "hybrid"] = "hybrid",
        fusion: Literal["rrf", "linear"] = "rrf",
    ) -> list[RetrievalHit]:
        if mode not in {"bm25", "dense", "hybrid"}:
            raise ValueError(f"unsupported retrieval mode: {mode}")
        if fusion not in {"rrf", "linear"}:
            raise ValueError(f"unsupported fusion mode: {fusion}")
        if not self.enable_cache:
            return await self._search_uncached(query, top_k=top_k, source_ids=source_ids, mode=mode, fusion=fusion)
        return await self._search_cached(query, top_k=top_k, source_ids=source_ids, mode=mode, fusion=fusion)

    async def _search_cached(
        self,
        query: str,
        *,
        top_k: int,
        source_ids: Sequence[str],
        mode: Literal["bm25", "dense", "hybrid"],
        fusion: Literal["rrf", "linear"],
    ) -> list[RetrievalHit]:
        snapshot = self._get_snapshot(source_ids)
        if snapshot is None or not snapshot.rows:
            return []

        rows = snapshot.rows
        n = len(rows)
        query_tokens = tokenize(query)

        bm25_scores = [0.0] * n
        for term in query_tokens:
            postings = snapshot.inverted_bm25.get(term)
            if postings:
                for doc_idx, weight in postings:
                    bm25_scores[doc_idx] += weight

        query_unit: tuple[float, ...] | None = None
        if mode in {"dense", "hybrid"}:
            mismatched = sorted(m for m in snapshot.embedding_models if m != self.embedder.model)
            if mismatched:
                raise RuntimeError(
                    f"embedding index mismatch: query uses {self.embedder.model}, "
                    f"documents use {mismatched}; resync sources"
                )
            query_unit = _normalize_vector(await self.embedder.embed_query(query))

        scored = [
            _Scored(
                row=rows[idx],
                bm25_score=bm25_scores[idx],
                dense_score=_dot(query_unit, snapshot.unit_vectors[idx]) if query_unit is not None else 0.0,
            )
            for idx in range(n)
        ]
        return self._rank_and_format(
            scored,
            query_tokens=query_tokens,
            top_k=top_k,
            mode=mode,
            fusion=fusion,
            heading_sets=snapshot.heading_token_sets,
            text_sets=snapshot.text_token_sets,
        )

    async def _search_uncached(
        self,
        query: str,
        *,
        top_k: int,
        source_ids: Sequence[str],
        mode: Literal["bm25", "dense", "hybrid"],
        fusion: Literal["rrf", "linear"],
    ) -> list[RetrievalHit]:
        self.full_db_loads += 1
        rows = self.database.current_chunks(source_ids)
        if not rows:
            return []
        query_tokens = tokenize(query)
        bm25_scores = _bm25(query_tokens, [tokenize(f"{row['heading']} {row['text']}") for row in rows])
        query_vector: list[float] | None = None
        if mode in {"dense", "hybrid"}:
            mismatched = sorted(
                {row["embedding_model"] for row in rows if row["embedding_model"] != self.embedder.model}
            )
            if mismatched:
                raise RuntimeError(
                    f"embedding index mismatch: query uses {self.embedder.model}, "
                    f"documents use {mismatched}; resync sources"
                )
            query_vector = await self.embedder.embed_query(query)
        scored = [
            _Scored(
                row=row,
                bm25_score=bm25_scores[index],
                dense_score=cosine_similarity(query_vector, row["embedding"]) if query_vector is not None else 0.0,
            )
            for index, row in enumerate(rows)
        ]
        return self._rank_and_format(scored, query_tokens=query_tokens, top_k=top_k, mode=mode, fusion=fusion)

    def _rank_and_format(
        self,
        scored: list[_Scored],
        *,
        query_tokens: Sequence[str],
        top_k: int,
        mode: Literal["bm25", "dense", "hybrid"],
        fusion: Literal["rrf", "linear"] = "rrf",
        heading_sets: Sequence[frozenset[str]] | None = None,
        text_sets: Sequence[frozenset[str]] | None = None,
    ) -> list[RetrievalHit]:
        bm25_order = sorted(scored, key=lambda item: (item.bm25_score, item.row["id"]), reverse=True)
        dense_order = sorted(scored, key=lambda item: (item.dense_score, item.row["id"]), reverse=True)
        if mode == "bm25":
            for rank, item in enumerate(bm25_order, start=1):
                item.bm25_rank = rank
                item.rrf_score = 1 / (self.rrf_k + rank)
                item.rerank_score = item.bm25_score
        elif mode == "dense":
            for rank, item in enumerate(dense_order, start=1):
                item.dense_rank = rank
                item.rrf_score = 1 / (self.rrf_k + rank)
                item.rerank_score = item.dense_score
        elif fusion == "linear":
            for rank, item in enumerate(bm25_order, start=1):
                item.bm25_rank = rank
            for rank, item in enumerate(dense_order, start=1):
                item.dense_rank = rank
            bm25_max = max((item.bm25_score for item in scored), default=0.0)
            bm25_min = min((item.bm25_score for item in scored), default=0.0)
            dense_max = max((item.dense_score for item in scored), default=0.0)
            dense_min = min((item.dense_score for item in scored), default=0.0)
            bm25_span = (bm25_max - bm25_min) or 1.0
            dense_span = (dense_max - dense_min) or 1.0
            for item in scored:
                norm_bm25 = (item.bm25_score - bm25_min) / bm25_span if bm25_max > bm25_min else 0.0
                norm_dense = (item.dense_score - dense_min) / dense_span if dense_max > dense_min else 0.0
                item.rrf_score = 0.5 * norm_bm25 + 0.5 * norm_dense
                item.rerank_score = item.rrf_score
        else:
            for rank, item in enumerate(bm25_order, start=1):
                item.bm25_rank = rank
                item.rrf_score += 1 / (self.rrf_k + rank)
            for rank, item in enumerate(dense_order, start=1):
                item.dense_rank = rank
                item.rrf_score += 1 / (self.rrf_k + rank)
            query_set = set(query_tokens)
            denom = max(1, len(query_set))
            if heading_sets is not None and text_sets is not None:
                for idx, item in enumerate(scored):
                    heading_coverage = len(query_set & heading_sets[idx]) / denom
                    text_coverage = len(query_set & text_sets[idx]) / denom
                    item.rerank_score = item.rrf_score + 0.02 * heading_coverage + 0.01 * text_coverage
            else:
                for item in scored:
                    heading_tokens = set(tokenize(item.row["heading"]))
                    text_tokens = set(tokenize(item.row["text"]))
                    heading_coverage = len(query_set & heading_tokens) / denom
                    text_coverage = len(query_set & text_tokens) / denom
                    item.rerank_score = item.rrf_score + 0.02 * heading_coverage + 0.01 * text_coverage

        final = sorted(scored, key=lambda item: (item.rerank_score, item.row["id"]), reverse=True)[:top_k]
        return [
            RetrievalHit(
                chunk_id=item.row["id"],
                source_id=item.row["source_id"],
                document_id=item.row["document_id"],
                document_version=item.row["document_version"],
                source_name=item.row["source_name"],
                source_url=item.row["canonical_url"] or item.row["source_url"],
                title=item.row["title"],
                heading=item.row["heading"],
                text=item.row["text"],
                bm25_score=round(item.bm25_score, 8),
                dense_score=round(item.dense_score, 8),
                rrf_score=round(item.rrf_score, 8),
                rerank_score=round(item.rerank_score, 8),
                ranks={"bm25": item.bm25_rank, "dense": item.dense_rank},
            )
            for item in final
        ]


def _bm25(query: Sequence[str], documents: Sequence[Sequence[str]], *, k1: float = 1.5, b: float = 0.75) -> list[float]:
    if not documents:
        return []
    average_length = sum(len(document) for document in documents) / len(documents) or 1.0
    document_frequency: Counter[str] = Counter()
    for document in documents:
        document_frequency.update(set(document))
    scores: list[float] = []
    for document in documents:
        frequencies = Counter(document)
        score = 0.0
        for term in query:
            frequency = frequencies.get(term, 0)
            if not frequency:
                continue
            df = document_frequency.get(term, 0)
            idf = math.log(1 + (len(documents) - df + 0.5) / (df + 0.5))
            denominator = frequency + k1 * (1 - b + b * len(document) / average_length)
            score += idf * frequency * (k1 + 1) / denominator
        scores.append(score)
    return scores
