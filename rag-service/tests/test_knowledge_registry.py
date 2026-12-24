from __future__ import annotations

import hashlib
from pathlib import Path

import pytest

from continuous_rag.database import Database
from continuous_rag.embeddings import HashingEmbedder
from continuous_rag.knowledge_registry import KnowledgeRegistry
from continuous_rag.models import ChunkDraft, SourceCreate


async def add_document(
    database: Database,
    embedder,
    *,
    name: str,
    url: str,
    chunks: list[tuple[str, str]],
):
    source = database.create_source(SourceCreate(name=name, url=url, tags=["agent"]))
    job = database.create_sync_job(source.id)
    database.mark_job_running(job.id)
    drafts = [
        ChunkDraft(
            ordinal=index,
            heading=heading,
            text=text,
            content_hash=hashlib.sha256(text.encode()).hexdigest(),
        )
        for index, (heading, text) in enumerate(chunks)
    ]
    embeddings = await embedder.embed_documents([f"{item.heading}\n{item.text}" for item in drafts])
    database.activate_document(
        job_id=job.id,
        source_id=source.id,
        title=name,
        canonical_url=url,
        content_hash=hashlib.sha256("\n".join(text for _, text in chunks).encode()).hexdigest(),
        etag=None,
        last_modified=None,
        chunks=drafts,
        embeddings=embeddings,
        embedding_model=embedder.model,
    )
    return source


@pytest.mark.asyncio
async def test_ten_interview_sources_merge_one_candidate_and_ten_mentions(tmp_path: Path) -> None:
    database = Database(tmp_path / "registry.db")
    database.initialize()
    embedder = HashingEmbedder(64)
    registry = KnowledgeRegistry(database, embedder)

    sources = []
    for index in range(10):
        source = await add_document(
            database,
            embedder,
            name=f"Company {index} Redis Interview",
            url=f"https://example.com/interview/{index}",
            chunks=[
                (
                    f"Company {index} - Q1：Redis Stream 如何保证可靠消费？",
                    "来源于《Redis 面经》的面试问题：Redis Stream 如何保证可靠消费？",
                )
            ],
        )
        sources.append(source)
        await registry.ingest_source(source.id)

    stats = registry.stats()
    assert stats["statuses"] == {"pending_enrichment": 1}
    assert stats["mentions"] == 10
    assert registry.published_topics() == []

    # Reprocessing one page must not inflate mentions or heat.
    before = registry._candidate_rows()[0]["heat_score"]
    report = await registry.ingest_source(sources[0].id, force=True)
    after = registry._candidate_rows()[0]["heat_score"]
    assert report.mention_count == 0
    assert registry.stats()["mentions"] == 10
    assert after == before


@pytest.mark.asyncio
async def test_foundation_evidence_enriches_pending_candidate_and_versions_it(tmp_path: Path) -> None:
    database = Database(tmp_path / "enrichment.db")
    database.initialize()
    embedder = HashingEmbedder(64)
    registry = KnowledgeRegistry(database, embedder)
    interview = await add_document(
        database,
        embedder,
        name="Redis Interview",
        url="https://example.com/interview",
        chunks=[("Q1：Redis Stream 有什么作用？", "来源于《Redis 面经》的面试问题：Redis Stream 有什么作用？")],
    )
    await registry.ingest_source(interview.id)

    article = await add_document(
        database,
        embedder,
        name="Redis Stream Guide",
        url="https://example.com/redis-stream",
        chunks=[
            (
                "Redis Stream 消息队列机制",
                "Redis Stream 是持久化消息流。它通过消费者组分配消息，通过 pending entries 和 ACK 机制跟踪处理状态，因此可以实现可恢复消费。",
            )
        ],
    )
    await registry.ingest_source(article.id)

    rows = registry._candidate_rows()
    assert len(rows) == 1
    assert rows[0]["status"] == "published"
    assert rows[0]["current_version"] == 1
    assert registry.stats()["mentions"] == 1
    assert registry.stats()["evidence"] == 1

    improved = await add_document(
        database,
        embedder,
        name="Redis Stream Reliability",
        url="https://example.com/redis-stream-reliability",
        chunks=[
            (
                "Redis Stream 消息队列机制",
                "Redis Stream 是持久化消息流。它通过消费者组、pending entries、ACK、幂等键和故障转移实现可靠消费；但是 ACK 不等于业务副作用一定成功，消费者崩溃、消息裁剪和重复执行仍是边界与风险，因此必须监控积压并提供人工恢复流程。",
            )
        ],
    )
    await registry.ingest_source(improved.id)
    assert registry._candidate_rows()[0]["current_version"] == 2
    assert registry.stats()["evidence"] == 2


@pytest.mark.asyncio
async def test_timeout_and_failure_are_related_not_merged(tmp_path: Path) -> None:
    database = Database(tmp_path / "relations.db")
    database.initialize()
    embedder = HashingEmbedder(64)
    registry = KnowledgeRegistry(database, embedder)
    timeout = await add_document(
        database,
        embedder,
        name="Agent Timeout",
        url="https://example.com/timeout",
        chunks=[("Agent 超时控制", "Agent 超时控制通过分层时间预算、取消传播和有限重试避免单步耗尽总预算。它的边界是写操作存在未知结果。")],
    )
    failure = await add_document(
        database,
        embedder,
        name="Agent Failure",
        url="https://example.com/failure",
        chunks=[("Agent 失败恢复", "Agent 失败恢复通过错误分类、检查点、幂等恢复和人工接管处理执行故障。它不能把所有失败都当成可重试错误。")],
    )
    await registry.ingest_source(timeout.id)
    await registry.ingest_source(failure.id)

    assert len(registry._candidate_rows()) == 2
    with database.connect() as connection:
        relation_count = connection.execute("SELECT COUNT(*) count FROM knowledge_relations").fetchone()["count"]
    assert relation_count == 1


@pytest.mark.asyncio
async def test_daily_selector_avoids_recent_point_even_when_hot(tmp_path: Path) -> None:
    database = Database(tmp_path / "selector.db")
    database.initialize()
    embedder = HashingEmbedder(64)
    registry = KnowledgeRegistry(database, embedder)
    for slug, heading, text in (
        ("timeout", "Agent 超时控制", "Agent 超时控制通过时间预算、取消传播和有限重试工作。它的边界是写操作可能出现未知结果。"),
        ("failure", "Agent 失败恢复", "Agent 失败恢复通过错误分类、检查点和人工接管工作。它的边界是不可恢复错误不能盲目重试。"),
    ):
        source = await add_document(
            database, embedder, name=heading, url=f"https://example.com/{slug}", chunks=[(heading, text)]
        )
        await registry.ingest_source(source.id)

    first = registry.select_daily("2026-11-19", learner_id="learner-1")
    second = registry.select_daily(
        "2026-11-20",
        learner_id="learner-1",
        recent_point_ids=[str(first["candidate"]["id"])],
    )
    assert first["candidate"]["id"] != second["candidate"]["id"]


class SemanticEmbedder:
    model = "semantic-test-v1"

    async def embed_documents(self, texts):
        return [await self.embed_query(text) for text in texts]

    async def embed_query(self, text):
        if "rag" in text.casefold():
            return [1.0, 0.0, 0.0]
        return [0.0, 1.0, 0.0]


@pytest.mark.asyncio
async def test_real_semantic_tier_merges_same_boundary(tmp_path: Path) -> None:
    database = Database(tmp_path / "semantic.db")
    database.initialize()
    embedder = SemanticEmbedder()
    registry = KnowledgeRegistry(database, embedder)
    first = await add_document(
        database,
        embedder,
        name="RAG Metrics",
        url="https://example.com/rag-metrics",
        chunks=[("RAG 离线检索指标设计", "RAG 评测通过 Recall、MRR 和 nDCG 衡量召回与排序效果，因为单一命中率不能解释排名质量。")],
    )
    second = await add_document(
        database,
        embedder,
        name="RAG Benchmark",
        url="https://example.com/rag-benchmark",
        chunks=[("RAG 搜索质量基准方法", "RAG 评测需要固定语料、查询和相关性标注，通过离线指标比较不同检索配置的效果。")],
    )
    await registry.ingest_source(first.id)
    await registry.ingest_source(second.id)

    assert registry.semantic_enabled is True
    assert len(registry._candidate_rows()) == 1
