from __future__ import annotations

import asyncio
import hashlib
from contextlib import suppress
from typing import Literal, Sequence

from .chunker import chunk_document
from .crawler import Fetcher
from .database import Database
from .embeddings import Embedder
from .generator import GroundedGenerator
from .knowledge_registry import KnowledgeRegistry, is_learning_chunk as _is_learning_chunk
from .models import (
    AnswerResponse,
    CatalogEvidenceRef,
    CatalogKnowledgePoint,
    CatalogTopic,
    SourceCreate,
    SourceView,
    SyncJobView,
)
from .parser import parse_html
from .retrieval import HybridRetriever


class RAGService:
    def __init__(
        self,
        *,
        database: Database,
        fetcher: Fetcher,
        embedder: Embedder,
        generator: GroundedGenerator,
        chunk_max_chars: int = 900,
        chunk_overlap_chars: int = 120,
    ) -> None:
        self.database = database
        self.fetcher = fetcher
        self.embedder = embedder
        self.generator = generator
        self.retriever = HybridRetriever(database, embedder)
        self.registry = KnowledgeRegistry(database, embedder)
        self.registry_lock = asyncio.Lock()
        self.chunk_max_chars = chunk_max_chars
        self.chunk_overlap_chars = chunk_overlap_chars
        self.queue: asyncio.Queue[str] = asyncio.Queue()
        self.worker_task: asyncio.Task[None] | None = None
        self.scheduler_task: asyncio.Task[None] | None = None
        self.registry_task: asyncio.Task[None] | None = None

    async def start(self) -> None:
        self.database.initialize()
        if self.worker_task is None:
            self.worker_task = asyncio.create_task(self._worker(), name="continuous-rag-sync-worker")
            for job_id in self.database.recover_sync_jobs():
                self.queue.put_nowait(job_id)
        if self.scheduler_task is None:
            self.scheduler_task = asyncio.create_task(self._scheduler(), name="continuous-rag-scheduler")
        if self.registry_task is None:
            self.registry_task = asyncio.create_task(self._bootstrap_registry(), name="knowledge-registry-bootstrap")

    async def stop(self) -> None:
        if self.registry_task is not None:
            self.registry_task.cancel()
            with suppress(asyncio.CancelledError):
                await self.registry_task
            self.registry_task = None
        if self.scheduler_task is not None:
            self.scheduler_task.cancel()
            with suppress(asyncio.CancelledError):
                await self.scheduler_task
            self.scheduler_task = None
        if self.worker_task is not None:
            self.worker_task.cancel()
            with suppress(asyncio.CancelledError):
                await self.worker_task
            self.worker_task = None

    def create_source(self, source: SourceCreate) -> SourceView:
        return self.database.create_source(source)

    def source_views(self) -> list[SourceView]:
        chunks = self.database.current_chunks(include_embeddings=False)
        totals: dict[str, int] = {}
        eligible: dict[str, int] = {}
        for chunk in chunks:
            source_id = str(chunk["source_id"])
            totals[source_id] = totals.get(source_id, 0) + 1
            if _is_learning_chunk(chunk):
                eligible[source_id] = eligible.get(source_id, 0) + 1
        return [
            source.model_copy(
                update={
                    "learning_chunk_count": eligible.get(source.id, 0),
                    "filtered_chunk_count": totals.get(source.id, 0) - eligible.get(source.id, 0),
                }
            )
            for source in self.database.list_sources()
        ]

    def enqueue_sync(self, source_id: str) -> SyncJobView:
        job = self.database.create_sync_job(source_id)
        self.queue.put_nowait(job.id)
        return job

    async def sync_now(self, source_id: str) -> SyncJobView:
        job = self.database.create_sync_job(source_id)
        await self._run_job(job.id)
        return self.database.get_sync_job(job.id)

    async def retrieve(
        self,
        query: str,
        *,
        top_k: int = 5,
        source_ids: Sequence[str] = (),
        mode: Literal["bm25", "dense", "hybrid"] = "hybrid",
    ):
        return await self.retriever.search(query, top_k=top_k, source_ids=source_ids, mode=mode)

    async def answer(
        self,
        query: str,
        *,
        top_k: int = 5,
        source_ids: Sequence[str] = (),
        use_llm: bool = True,
        mode: Literal["bm25", "dense", "hybrid"] = "hybrid",
    ) -> AnswerResponse:
        hits = await self.retrieve(query, top_k=top_k, source_ids=source_ids, mode=mode)
        return await self.generator.answer(query, hits, use_llm=use_llm)

    def catalog_topics(self) -> list[CatalogTopic]:
        return [CatalogTopic.model_validate(value) for value in self.registry.published_topics()]

    def daily_knowledge_point(
        self,
        learning_date: str,
        topic_id: str = "",
        *,
        learner_id: str = "anonymous",
        recent_point_ids: Sequence[str] = (),
        weak_topics: Sequence[str] = (),
    ) -> CatalogKnowledgePoint:
        if topic_id and not topic_id.startswith("rag:"):
            raise ValueError("continuous RAG topic id must start with rag:")
        selected = self.registry.select_daily(
            learning_date,
            topic_id=topic_id,
            learner_id=learner_id,
            recent_point_ids=recent_point_ids,
            weak_topics=weak_topics,
        )
        candidate, evidence, version = selected["candidate"], selected["evidence"], selected["version"]
        resolved_topic_id = f"rag:{evidence['source_id']}"
        source_url = str(evidence["source_url"])
        content = (
            f"## {candidate['canonical_title']}\n\n{str(version['content']).strip()}\n\n"
            f"> 来源：[{evidence['source_name']}]({source_url}) · 文档版本 {evidence['document_version']}"
        )
        return CatalogKnowledgePoint(
            id=str(candidate["id"]),
            topicId=resolved_topic_id,
            topicName=str(evidence["source_name"]),
            title=str(candidate["canonical_title"]),
            learningContent=content,
            source=source_url,
            evidenceRefs=[
                CatalogEvidenceRef(
                    id=str(evidence["id"]),
                    sourceId=str(evidence["source_id"]),
                    locator=str(evidence["locator"]),
                )
            ],
        )

    async def rebuild_knowledge_registry(self, *, force: bool = False):
        reports = []
        async with self.registry_lock:
            for source in self.database.list_sources():
                if not source.current_document_id:
                    continue
                reports.append(await self.registry.ingest_source(source.id, force=force))
        return reports

    async def _bootstrap_registry(self) -> None:
        await self.rebuild_knowledge_registry()

    async def _worker(self) -> None:
        while True:
            job_id = await self.queue.get()
            try:
                await self._run_job(job_id)
            finally:
                self.queue.task_done()

    async def _scheduler(self) -> None:
        while True:
            for source_id in self.database.due_source_ids():
                try:
                    self.enqueue_sync(source_id)
                except ValueError:
                    continue
            await asyncio.sleep(30)

    async def _run_job(self, job_id: str) -> None:
        job = self.database.get_sync_job(job_id)
        try:
            self.database.mark_job_running(job_id)
            source = self.database.get_source_record(job.source_id)
            if source.get("current_document_id") and source.get("embedding_model") != self.embedder.model:
                current_chunks = self.database.current_chunks([job.source_id])
                embeddings = await self.embedder.embed_documents(
                    [f"{chunk['heading']}\n{chunk['text']}" for chunk in current_chunks]
                )
                self.database.replace_current_embeddings(
                    job_id=job_id,
                    source_id=job.source_id,
                    chunk_ids=[str(chunk["id"]) for chunk in current_chunks],
                    embeddings=embeddings,
                    embedding_model=self.embedder.model,
                )
                async with self.registry_lock:
                    await self.registry.ingest_source(job.source_id)
                return
            fetched = await self.fetcher.fetch(
                source["url"], etag=source.get("etag"), last_modified=source.get("last_modified")
            )
            if fetched.not_modified:
                self.database.mark_job_unchanged(
                    job_id,
                    job.source_id,
                    etag=fetched.etag,
                    last_modified=fetched.last_modified,
                )
                async with self.registry_lock:
                    await self.registry.ingest_source(job.source_id)
                return
            if fetched.body is None:
                raise RuntimeError("crawler returned an empty body")
            document = parse_html(fetched.body, fetched.url, fetched.content_type)
            content_hash = hashlib.sha256(document.text.encode("utf-8")).hexdigest()
            if source.get("content_hash") == content_hash:
                self.database.mark_job_unchanged(
                    job_id,
                    job.source_id,
                    etag=fetched.etag,
                    last_modified=fetched.last_modified,
                )
                async with self.registry_lock:
                    await self.registry.ingest_source(job.source_id)
                return
            chunks = chunk_document(
                document,
                max_chars=self.chunk_max_chars,
                overlap_chars=self.chunk_overlap_chars,
            )
            embeddings = await self.embedder.embed_documents(
                [f"{chunk.heading}\n{chunk.text}" for chunk in chunks]
            )
            self.database.activate_document(
                job_id=job_id,
                source_id=job.source_id,
                title=document.title,
                canonical_url=document.canonical_url,
                content_hash=content_hash,
                etag=fetched.etag,
                last_modified=fetched.last_modified,
                chunks=chunks,
                embeddings=embeddings,
                embedding_model=self.embedder.model,
            )
            async with self.registry_lock:
                await self.registry.ingest_source(job.source_id)
        except Exception as exc:
            self.database.mark_job_failed(job_id, f"{type(exc).__name__}: {exc}")

