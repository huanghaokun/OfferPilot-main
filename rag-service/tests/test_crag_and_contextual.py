from __future__ import annotations

import hashlib
from pathlib import Path

import pytest

from continuous_rag.chunker import chunk_document, chunk_document_fixed
from continuous_rag.crag import CRAGRetriever, expand_query
from continuous_rag.database import Database
from continuous_rag.embeddings import HashingEmbedder
from continuous_rag.models import ParsedDocument, ParsedSection, SourceCreate
from continuous_rag.retrieval import HybridRetriever


def test_contextual_chunking_injects_document_and_section_prefix() -> None:
    doc = ParsedDocument(
        title="全栈工程 - SSE 流式传输",
        canonical_url="https://example.com/sse",
        text="使用 Content-Type: text/event-stream，每 15 秒发送心跳注释帧，客户端通过 Last-Event-ID 实现断线重连。",
        sections=[
            ParsedSection(
                heading="工程实现要点",
                text="使用 Content-Type: text/event-stream，每 15 秒发送心跳注释帧，客户端通过 Last-Event-ID 实现断线重连。",
            )
        ],
    )
    plain = chunk_document(doc, contextual_prefix=False)
    contextual = chunk_document(doc, contextual_prefix=True)
    fixed = chunk_document_fixed(doc, chunk_size=120, overlap_chars=20)

    assert len(plain) == 1 and len(contextual) == 1 and len(fixed) >= 1
    assert not plain[0].text.startswith("[文档:")
    assert contextual[0].text.startswith("[文档: 全栈工程 - SSE 流式传输 | 章节: 工程实现要点]")


def test_bilingual_query_expansion() -> None:
    expanded = expand_query("流式输出断线怎么重连")
    assert "SSE" in expanded
    assert "Last-Event-ID" in expanded


@pytest.mark.asyncio
async def test_crag_passes_in_domain_expands_ambiguous_and_rejects_ood(tmp_path: Path) -> None:
    db = Database(tmp_path / "crag.db")
    db.initialize()
    embedder = HashingEmbedder(dimensions=256)

    docs = [
        ParsedDocument(
            title="RAG 分块策略",
            canonical_url="https://example.com/chunking",
            text="In RAG systems, chunk_size and overlap (10-20%) balance context preservation and retrieval precision.",
            sections=[
                ParsedSection(
                    heading="Chunking Strategy",
                    text="In RAG systems, chunk_size and overlap (10-20%) balance context preservation and retrieval precision.",
                )
            ],
        ),
        ParsedDocument(
            title="SSE 流式传输",
            canonical_url="https://example.com/sse",
            text="Server-Sent Events uses text/event-stream over HTTP with automatic Last-Event-ID reconnect and heartbeat comments.",
            sections=[
                ParsedSection(
                    heading="SSE vs WebSocket",
                    text="Server-Sent Events uses text/event-stream over HTTP with automatic Last-Event-ID reconnect and heartbeat comments.",
                )
            ],
        ),
    ]

    for idx, doc in enumerate(docs):
        source = db.create_source(SourceCreate(name=doc.title, url=doc.canonical_url, tags=["agent"]))
        chunks = chunk_document(doc, contextual_prefix=True)
        vecs = await embedder.embed_documents([f"{c.heading}\n{c.text}" for c in chunks])
        job = db.create_sync_job(source.id)
        db.activate_document(
            job_id=job.id,
            source_id=source.id,
            title=doc.title,
            canonical_url=doc.canonical_url,
            content_hash=hashlib.sha256(f"doc-{idx}".encode()).hexdigest(),
            etag=None,
            last_modified=None,
            chunks=chunks,
            embeddings=vecs,
            embedding_model=embedder.model,
        )

    retriever = HybridRetriever(db, embedder, enable_cache=True)
    # Verify linear fusion mode works cleanly too
    linear_hits = await retriever.search("SSE Last-Event-ID reconnect", top_k=2, mode="hybrid", fusion="linear")
    assert len(linear_hits) == 2

    crag = CRAGRetriever(retriever)

    # 1) High-confidence in-domain query -> pass
    in_domain = await crag.search("SSE text/event-stream Last-Event-ID heartbeat", top_k=2)
    assert in_domain.verdict == "correct"
    assert in_domain.action == "pass"
    assert len(in_domain.hits) >= 1

    # 2) Short cross-lingual query -> expanded recovery
    cross_lingual = await crag.search("切片重叠怎么选", top_k=2)
    assert cross_lingual.action == "expanded"
    assert len(cross_lingual.hits) >= 1
    assert "RAG 分块策略" in cross_lingual.hits[0].title

    # 3) Out-of-domain noise query -> rejected (0 noisy hits returned!)
    ood = await crag.search("西红柿炒鸡蛋放多少克盐和糖最好吃", top_k=2)
    assert ood.verdict == "incorrect"
    assert ood.action == "rejected"
    assert ood.hits == []
