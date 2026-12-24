from __future__ import annotations

import hashlib
from pathlib import Path

import pytest

from continuous_rag.database import Database
from continuous_rag.embeddings import HashingEmbedder
from continuous_rag.models import ChunkDraft, SourceCreate
from continuous_rag.retrieval import HybridRetriever


async def _seed_source(db: Database, embedder: HashingEmbedder, name: str, url: str, chunks: list[tuple[str, str]]) -> str:
    source = db.create_source(SourceCreate(name=name, url=url, tags=["agent"]))
    drafts = [
        ChunkDraft(
            ordinal=idx,
            heading=heading,
            text=text,
            content_hash=hashlib.sha256(text.encode("utf-8")).hexdigest(),
        )
        for idx, (heading, text) in enumerate(chunks)
    ]
    vectors = await embedder.embed_documents([f"{d.heading}\n{d.text}" for d in drafts])
    job = db.create_sync_job(source.id)
    db.activate_document(
        job_id=job.id,
        source_id=source.id,
        title=name,
        canonical_url=url,
        content_hash=hashlib.sha256(f"{name}:{len(chunks)}".encode("utf-8")).hexdigest(),
        etag=None,
        last_modified=None,
        chunks=drafts,
        embeddings=vectors,
        embedding_model=embedder.model,
    )
    return source.id


@pytest.mark.asyncio
async def test_cached_retriever_matches_uncached_exact_results_and_auto_invalidates(tmp_path: Path) -> None:
    db = Database(tmp_path / "rag.db")
    db.initialize()
    embedder = HashingEmbedder(dimensions=128)
    source_id = await _seed_source(
        db,
        embedder,
        "Go Concurrency",
        "https://example.com/go",
        [
            ("Channel Semaphore", "Use buffered chan struct{} to bound concurrent LLM calls and prevent 429 rate limits."),
            ("SQLite WAL", "Enable WAL mode and ON CONFLICT DO NOTHING for idempotent command persistence."),
            ("SSE Last-Event-ID", "Replay monotonic sequence numbers after Last-Event-ID for lossless reconnection."),
        ],
    )

    uncached = HybridRetriever(db, embedder, enable_cache=False)
    cached = HybridRetriever(db, embedder, enable_cache=True)

    for mode in ("bm25", "dense", "hybrid"):
        q = "buffered channel semaphore rate limit"
        expected = await uncached.search(q, top_k=3, mode=mode)
        actual_cold = await cached.search(q, top_k=3, mode=mode)
        actual_hot = await cached.search(q, top_k=3, mode=mode)
        assert [h.chunk_id for h in actual_cold] == [h.chunk_id for h in expected]
        assert [h.chunk_id for h in actual_hot] == [h.chunk_id for h in expected]
        for a, e in zip(actual_hot, expected):
            assert abs(a.bm25_score - e.bm25_score) < 1e-6
            assert abs(a.dense_score - e.dense_score) < 1e-6
            assert abs(a.rerank_score - e.rerank_score) < 1e-6

    assert cached.full_db_loads == 1
    assert cached.cache_hits == 5

    # Commit a new document version — cache must auto-invalidate via version fingerprint!
    new_drafts = [
        ChunkDraft(
            ordinal=0,
            heading="MCP JSON-RPC",
            text="Expose search_knowledge over stdio and Streamable HTTP.",
            content_hash=hashlib.sha256(b"mcp").hexdigest(),
        )
    ]
    new_vecs = await embedder.embed_documents([f"{new_drafts[0].heading}\n{new_drafts[0].text}"])
    job2 = db.create_sync_job(source_id)
    db.activate_document(
        job_id=job2.id,
        source_id=source_id,
        title="Go Concurrency v2",
        canonical_url="https://example.com/go",
        content_hash=hashlib.sha256(b"v2").hexdigest(),
        etag=None,
        last_modified=None,
        chunks=new_drafts,
        embeddings=new_vecs,
        embedding_model=embedder.model,
    )

    after_update = await cached.search("MCP JSON-RPC stdio", top_k=3, mode="hybrid")
    assert len(after_update) == 1
    assert after_update[0].heading == "MCP JSON-RPC"
    assert cached.full_db_loads == 2
