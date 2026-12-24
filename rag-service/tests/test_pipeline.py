from __future__ import annotations

from pathlib import Path

import pytest

from continuous_rag.crawler import FetchResult
from continuous_rag.database import Database
from continuous_rag.embeddings import HashingEmbedder
from continuous_rag.generator import GroundedGenerator, GroundingError, _validated_citations
from continuous_rag.models import SourceCreate
from continuous_rag.parser import parse_html
from continuous_rag.service import RAGService, _is_learning_chunk


HTML = b"""
<!doctype html><html><head><title>Agent Guide</title>
<link rel="canonical" href="https://example.com/agent"></head><body><main>
<h1>What is Agent</h1><p>An Agent advances a goal and keeps state.</p>
<h2>Agent Components</h2><p>Agent = LLM + Context + Tools. A planner chooses the next action.</p>
<h2>Execution Loop</h2><p>Read context, call tools, update state, and stop when the goal is complete.</p>
</main></body></html>
"""


class FakeFetcher:
    def __init__(self) -> None:
        self.calls = 0

    async def fetch(self, url: str, *, etag: str | None = None, last_modified: str | None = None):
        self.calls += 1
        if etag == '"v1"':
            return FetchResult(url=url, status_code=304, body=None, content_type="text/html", etag=etag,
                               last_modified=last_modified, not_modified=True)
        return FetchResult(url=url, status_code=200, body=HTML, content_type="text/html; charset=utf-8",
                           etag='"v1"', last_modified="Wed, 01 Jan 2025 00:00:00 GMT")


def make_service(tmp_path: Path) -> RAGService:
    return RAGService(
        database=Database(tmp_path / "rag.db"),
        fetcher=FakeFetcher(),
        embedder=HashingEmbedder(128),
        generator=GroundedGenerator(base_url="https://example.com", api_key="", model="test"),
        chunk_max_chars=180,
        chunk_overlap_chars=20,
    )


def test_parser_preserves_heading_and_canonical_url() -> None:
    parsed = parse_html(HTML, "https://example.com/redirect")
    assert parsed.canonical_url == "https://example.com/agent"
    assert [section.heading for section in parsed.sections] == ["What is Agent", "Agent Components", "Execution Loop"]


def test_nowcoder_parser_excludes_identity_comments_and_recommendations() -> None:
    html = """
    <html><head><title>Agent 一面_牛客网</title></head><body>
      <div>作者昵称 某大学</div><h1>Agent 一面</h1>
      <p>面试问题：</p><p>1. RAG 的完整流程是什么？</p>
      <p>2. Agent 如何处理工具调用失败？</p>
      <p>3. 如何建立检索评测集并避免数据泄漏？</p>
      <p>4. 混合检索中的 BM25、Dense 和 RRF 分别解决什么问题？</p>
      <p>5. 模型输出引用不存在的文档时应该如何失败关闭？</p>
      <h2>全部评论</h2><p>评论用户：可以看看简历吗？</p>
      <h2>相关推荐</h2><p>其他无关面经</p>
    </body></html>
    """.encode()

    parsed = parse_html(
        html,
        "https://www.nowcoder.com/feed/main/detail/example",
        "text/html; charset=utf-8",
    )

    assert parsed.title == "Agent 一面"
    assert "RAG 的完整流程" in parsed.text
    assert "作者昵称" not in parsed.text
    assert "评论用户" not in parsed.text
    assert "其他无关面经" not in parsed.text
    assert len(parsed.sections) == 5
    assert parsed.sections[3].heading.startswith("Agent 一面 - Q4")


@pytest.mark.asyncio
async def test_sync_is_versioned_and_conditional(tmp_path: Path) -> None:
    service = make_service(tmp_path)
    service.database.initialize()
    source = service.create_source(SourceCreate(name="Agent", url="https://example.com/agent"))

    first = await service.sync_now(source.id)
    second = await service.sync_now(source.id)

    assert first.status == "succeeded"
    assert first.document_version == 1
    assert first.chunk_count == 3
    assert second.status == "unchanged"
    assert second.document_version == 1
    assert service.database.get_source(source.id).version == 1


@pytest.mark.asyncio
async def test_hybrid_retrieval_and_extractive_answer(tmp_path: Path) -> None:
    service = make_service(tmp_path)
    service.database.initialize()
    source = service.create_source(SourceCreate(name="Agent", url="https://example.com/agent"))
    await service.sync_now(source.id)

    hits = await service.retrieve("What modules are in Agent LLM Context Tools?", top_k=2)
    answer = await service.answer("What modules are in Agent LLM Context Tools?", top_k=2, use_llm=False)

    assert hits[0].heading == "Agent Components"
    assert answer.grounded is True
    assert answer.citations
    assert {citation.chunk_id for citation in answer.citations} <= {hit.chunk_id for hit in answer.retrieval}


@pytest.mark.asyncio
async def test_synced_source_becomes_a_stable_assessment_catalog(tmp_path: Path) -> None:
    service = make_service(tmp_path)
    service.database.initialize()
    source = service.create_source(
        SourceCreate(name="Agent Guide", url="https://example.com/agent", tags=["agent", "architecture"])
    )
    await service.sync_now(source.id)

    topics = service.catalog_topics()
    first = service.daily_knowledge_point("2026-11-19", topics[0].id)
    replay = service.daily_knowledge_point("2026-11-19", topics[0].id)
    next_day = service.daily_knowledge_point("2026-11-20", topics[0].id)

    assert topics[0].id == f"rag:{source.id}"
    assert topics[0].chunkCount == 3
    assert topics[0].tags == ["agent", "architecture"]
    assert first == replay
    assert first.id != next_day.id
    assert first.id.startswith("kp_")
    assert first.evidenceRefs[0].id.startswith("evidence_")
    assert first.evidenceRefs[0].sourceId == source.id
    assert first.source == "https://example.com/agent"
    assert "文档版本 1" in first.learningContent


@pytest.mark.asyncio
async def test_retrieval_modes_keep_ablation_boundaries(tmp_path: Path) -> None:
    service = make_service(tmp_path)
    service.database.initialize()
    source = service.create_source(SourceCreate(name="Agent", url="https://example.com/agent"))
    await service.sync_now(source.id)

    bm25 = await service.retrieve("Agent Context Tools", top_k=1, mode="bm25")
    dense = await service.retrieve("Agent Context Tools", top_k=1, mode="dense")
    hybrid = await service.retrieve("Agent Context Tools", top_k=1, mode="hybrid")

    assert bm25[0].ranks["bm25"] is not None and bm25[0].ranks["dense"] is None
    assert dense[0].ranks["bm25"] is None and dense[0].ranks["dense"] is not None
    assert hybrid[0].ranks["bm25"] is not None and hybrid[0].ranks["dense"] is not None


@pytest.mark.asyncio
async def test_same_content_without_cache_headers_does_not_create_version(tmp_path: Path) -> None:
    service = make_service(tmp_path)
    service.database.initialize()
    source = service.create_source(SourceCreate(name="Agent", url="https://example.com/agent"))
    await service.sync_now(source.id)
    record = service.database.get_source_record(source.id)
    with service.database.connect() as connection:
        connection.execute("UPDATE sources SET etag = NULL, last_modified = NULL WHERE id = ?", (source.id,))

    second = await service.sync_now(source.id)

    assert record["content_hash"]
    assert second.status == "unchanged"
    assert service.database.get_source(source.id).version == 1


@pytest.mark.asyncio
async def test_scheduled_source_moves_next_sync_after_success(tmp_path: Path) -> None:
    service = make_service(tmp_path)
    service.database.initialize()
    source = service.create_source(
        SourceCreate(
            name="Scheduled Agent",
            url="https://example.com/scheduled-agent",
            sync_interval_minutes=60,
        )
    )
    assert source.id in service.database.due_source_ids()

    await service.sync_now(source.id)

    refreshed = service.database.get_source(source.id)
    assert refreshed.next_sync_at is not None
    assert source.id not in service.database.due_source_ids()


@pytest.mark.asyncio
async def test_embedding_model_change_reindexes_without_refetching(tmp_path: Path) -> None:
    first = make_service(tmp_path)
    first.database.initialize()
    source = first.create_source(SourceCreate(name="Agent", url="https://example.com/agent"))
    await first.sync_now(source.id)

    second_fetcher = FakeFetcher()
    second = RAGService(
        database=first.database,
        fetcher=second_fetcher,
        embedder=HashingEmbedder(256),
        generator=GroundedGenerator(base_url="https://example.com", api_key="", model="test"),
        chunk_max_chars=180,
        chunk_overlap_chars=20,
    )
    reindex_job = await second.sync_now(source.id)
    hits = await second.retrieve("Agent Context Tools", top_k=2)

    assert reindex_job.status == "succeeded"
    assert reindex_job.document_version == 1
    assert reindex_job.chunk_count == 3
    assert second_fetcher.calls == 0
    assert second.database.get_source(source.id).embedding_model == "hashing-lexical-256"
    assert hits


def test_citation_whitelist_fails_closed() -> None:
    with pytest.raises(GroundingError):
        _validated_citations(["chk_not_retrieved"], [])


def test_question_only_interview_chunk_is_not_learning_material() -> None:
    assert not _is_learning_chunk(
        {
            "heading": "恒生一面 - Q2：你是如何对比 AI Coding 生成代码质量高低的？",
            "text": "来源于《恒生一面》的面试问题：你是如何对比 AI Coding 生成代码质量高低的？",
        }
    )
    assert _is_learning_chunk(
        {
            "heading": "如何评估 AI Coding 的代码质量",
            "text": "代码质量不能只看能否编译。应同时评估测试通过率、静态检查缺陷、可维护性和安全问题，并使用固定数据集与人工复核校准自动指标。",
        }
    )

