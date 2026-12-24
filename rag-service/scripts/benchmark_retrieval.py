"""Reproducible benchmark comparing Uncached SQLite Scan vs Version-Keyed Snapshot Cache
across BM25, Dense, and Hybrid (RRF k=60) retrieval modes.

Run from rag-service/:
    python scripts/benchmark_retrieval.py
"""
from __future__ import annotations

import asyncio
import hashlib
import statistics
import tempfile
import time
from pathlib import Path

from continuous_rag.database import Database
from continuous_rag.embeddings import HashingEmbedder
from continuous_rag.models import ChunkDraft, SourceCreate
from continuous_rag.retrieval import HybridRetriever


TOPICS = [
    ("Go Agent Harness", "Use buffered channel semaphore and context timeout to bound concurrent LLM sub-agents and prevent 429 rate limits."),
    ("SQLite Idempotency", "Apply ON CONFLICT DO NOTHING with clientAnswerId, request_hash, and CAS optimistic locking for safe retries."),
    ("SSE Resumable Stream", "Attach monotonic sequence IDs as SSE id frames and replay events after Last-Event-ID on reconnect with keepalive heartbeats."),
    ("Hybrid RAG RRF", "Combine BM25 lexical matching with dense cosine similarity via Reciprocal Rank Fusion k=60 and heading coverage boost."),
    ("MCP Protocol", "Implement JSON-RPC 2.0 initialize, tools/list, tools/call, and resources/read over stdio and authenticated HTTP."),
    ("W3C TraceContext", "Propagate traceparent headers across Go and Python services and export sanitized OTLP JSON spans to Jaeger or Langfuse."),
    ("SSRF Defense", "Validate URL schemes, resolve DNS, block private IP ranges and metadata endpoints, and enforce robots.txt and max response bytes."),
    ("Offline Eval Gate", "Run deterministic provider-free CI evaluation checking duplicate question rate, evidence ref validity, and zero privacy leaks."),
]

QUERIES = [
    "buffered channel semaphore bound concurrent LLM calls",
    "clientAnswerId SQLite idempotency optimistic lock CAS",
    "SSE Last-Event-ID reconnect sequence replay keepalive",
    "BM25 dense cosine similarity Reciprocal Rank Fusion RRF",
    "MCP JSON-RPC stdio tools/call resources/read",
    "W3C traceparent OTLP distributed tracing Go Python",
    "SSRF private IP block robots.txt max response bytes",
    "deterministic offline eval evidence validity zero privacy leak",
]


def percentile(values: list[float], p: float) -> float:
    if not values:
        return 0.0
    ordered = sorted(values)
    idx = min(len(ordered) - 1, max(0, int(round((p / 100.0) * (len(ordered) - 1)))))
    return ordered[idx]


async def run_benchmark(num_chunks: int = 1000, iterations: int = 40, dimensions: int = 256) -> None:
    with tempfile.TemporaryDirectory(prefix="offerpilot-rag-bench-") as tmp:
        db = Database(Path(tmp) / "bench.db")
        db.initialize()
        embedder = HashingEmbedder(dimensions=dimensions)

        sources_count = 4
        chunks_per_source = num_chunks // sources_count
        for s_idx in range(sources_count):
            source = db.create_source(
                SourceCreate(
                    name=f"Engineering Corpus {s_idx + 1}",
                    url=f"https://docs.example.com/corpus-{s_idx + 1}",
                    tags=["backend", "agent"],
                )
            )
            drafts: list[ChunkDraft] = []
            for c_idx in range(chunks_per_source):
                heading, body = TOPICS[(s_idx * chunks_per_source + c_idx) % len(TOPICS)]
                text = f"[Doc {s_idx + 1}-{c_idx}] {body} Additional engineering notes for benchmark chunk {c_idx}."
                drafts.append(
                    ChunkDraft(
                        ordinal=c_idx,
                        heading=f"{heading} #{c_idx}",
                        text=text,
                        content_hash=hashlib.sha256(text.encode("utf-8")).hexdigest(),
                    )
                )
            vectors = await embedder.embed_documents([f"{d.heading}\n{d.text}" for d in drafts])
            job = db.create_sync_job(source.id)
            db.activate_document(
                job_id=job.id,
                source_id=source.id,
                title=f"Engineering Corpus {s_idx + 1}",
                canonical_url=f"https://docs.example.com/corpus-{s_idx + 1}",
                content_hash=hashlib.sha256(f"corpus-{s_idx}".encode("utf-8")).hexdigest(),
                etag=None,
                last_modified=None,
                chunks=drafts,
                embeddings=vectors,
                embedding_model=embedder.model,
            )

        uncached = HybridRetriever(db, embedder, enable_cache=False)
        cached = HybridRetriever(db, embedder, enable_cache=True)

        # Warm up cached index once
        t0 = time.perf_counter()
        await cached.search(QUERIES[0], top_k=5, mode="hybrid")
        cold_build_ms = (time.perf_counter() - t0) * 1000.0

        print(f"Dataset: {num_chunks} chunks ({sources_count} sources), dim={dimensions}, queries={iterations}")
        print(f"Cached snapshot cold-build time: {cold_build_ms:.2f} ms\n")

        for mode in ("bm25", "dense", "hybrid"):
            uncached_ms: list[float] = []
            cached_ms: list[float] = []
            exact_matches = 0

            for i in range(iterations):
                q = QUERIES[i % len(QUERIES)]
                t_u0 = time.perf_counter()
                res_u = await uncached.search(q, top_k=5, mode=mode)
                uncached_ms.append((time.perf_counter() - t_u0) * 1000.0)

                t_c0 = time.perf_counter()
                res_c = await cached.search(q, top_k=5, mode=mode)
                cached_ms.append((time.perf_counter() - t_c0) * 1000.0)

                if [h.chunk_id for h in res_u] == [h.chunk_id for h in res_c]:
                    exact_matches += 1

            u_p50, u_p95 = statistics.median(uncached_ms), percentile(uncached_ms, 95)
            c_p50, c_p95 = statistics.median(cached_ms), percentile(cached_ms, 95)
            u_qps = iterations / (sum(uncached_ms) / 1000.0)
            c_qps = iterations / (sum(cached_ms) / 1000.0)
            speedup = u_p95 / max(c_p95, 1e-6)
            print(
                f"Mode={mode:<6} | Uncached P50={u_p50:7.2f}ms P95={u_p95:7.2f}ms ({u_qps:6.1f} QPS)"
                f" | Cached P50={c_p50:6.2f}ms P95={c_p95:6.2f}ms ({c_qps:7.1f} QPS)"
                f" | Speedup={speedup:5.1f}x | Top-5 ExactMatch={exact_matches}/{iterations}"
            )

        print(
            f"\nFull SQLite chunk-table scans -> Uncached: {uncached.full_db_loads}, "
            f"Cached: {cached.full_db_loads} (cache_hits={cached.cache_hits})"
        )


if __name__ == "__main__":
    asyncio.run(run_benchmark())
