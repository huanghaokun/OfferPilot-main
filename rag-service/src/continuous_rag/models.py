from __future__ import annotations

from datetime import datetime
from typing import Any, Literal

from pydantic import BaseModel, Field, HttpUrl


class SourceCreate(BaseModel):
    name: str = Field(min_length=1, max_length=120)
    url: HttpUrl
    tags: list[str] = Field(default_factory=list, max_length=20)
    enabled: bool = True
    sync_interval_minutes: int | None = Field(default=None, ge=5, le=10080)


class SourceView(BaseModel):
    id: str
    name: str
    url: str
    canonical_url: str | None = None
    version: int
    status: str
    enabled: bool
    sync_interval_minutes: int | None = None
    next_sync_at: datetime | None = None
    embedding_model: str | None = None
    current_document_id: str | None = None
    last_synced_at: datetime | None = None
    error: str | None = None
    tags: list[str] = Field(default_factory=list)
    learning_chunk_count: int = 0
    filtered_chunk_count: int = 0


class SyncJobView(BaseModel):
    id: str
    source_id: str
    status: Literal["queued", "running", "succeeded", "unchanged", "failed"]
    started_at: datetime | None = None
    finished_at: datetime | None = None
    document_version: int | None = None
    chunk_count: int = 0
    error: str | None = None


class ParsedSection(BaseModel):
    heading: str
    text: str


class ParsedDocument(BaseModel):
    title: str
    canonical_url: str
    sections: list[ParsedSection]
    text: str
    links: list[str] = Field(default_factory=list)


class ChunkDraft(BaseModel):
    ordinal: int
    heading: str
    text: str
    content_hash: str


class RetrievalRequest(BaseModel):
    query: str = Field(min_length=1, max_length=2000)
    top_k: int = Field(default=5, ge=1, le=20)
    source_ids: list[str] = Field(default_factory=list, max_length=50)
    mode: Literal["bm25", "dense", "hybrid"] = "hybrid"


class RetrievalHit(BaseModel):
    chunk_id: str
    source_id: str
    document_id: str
    document_version: int
    source_name: str
    source_url: str
    title: str
    heading: str
    text: str
    bm25_score: float
    dense_score: float
    rrf_score: float
    rerank_score: float
    ranks: dict[str, int | None]


class AnswerRequest(RetrievalRequest):
    use_llm: bool = True


class Citation(BaseModel):
    chunk_id: str
    source_name: str
    url: str
    heading: str
    document_version: int


class AnswerResponse(BaseModel):
    answer: str
    citations: list[Citation]
    grounded: bool
    generator: str
    retrieval: list[RetrievalHit]


class CatalogTopic(BaseModel):
    id: str
    name: str
    description: str
    sourceCount: int = 1
    chunkCount: int
    tags: list[str] = Field(default_factory=list)


class CatalogEvidenceRef(BaseModel):
    id: str
    sourceId: str
    locator: str


class CatalogKnowledgePoint(BaseModel):
    id: str
    topicId: str
    topicName: str
    title: str
    learningContent: str
    source: str
    evidenceRefs: list[CatalogEvidenceRef]


class LLMAnswer(BaseModel):
    answer: str = Field(min_length=1)
    citation_ids: list[str] = Field(min_length=1)


class EvalCase(BaseModel):
    id: str
    category: str = "exact"
    query: str
    relevant_headings: list[str] = Field(min_length=1)
    source_urls: list[str] = Field(default_factory=list)
    required_keywords: list[str] = Field(default_factory=list)
    review_status: Literal["draft", "human_verified"] = "human_verified"
    notes: str = ""


class EvalCaseResult(BaseModel):
    id: str
    hit: bool
    reciprocal_rank: float
    ndcg: float
    first_relevant_rank: int | None
    returned_headings: list[str]


class EvalReport(BaseModel):
    case_count: int
    top_k: int
    recall_at_k: float
    mrr_at_k: float
    ndcg_at_k: float
    cases: list[EvalCaseResult]
    metadata: dict[str, Any] = Field(default_factory=dict)


class DiscoveryRule(BaseModel):
    domain: str = Field(min_length=1)
    path_prefixes: list[str] = Field(default_factory=lambda: ["/"])
    max_depth: int = Field(default=0, ge=0, le=5)


class CollectionManifest(BaseModel):
    id: str = Field(pattern=r"^[a-z0-9][a-z0-9_-]{1,63}$")
    name: str = Field(min_length=1, max_length=120)
    seed_urls: list[HttpUrl] = Field(min_length=1, max_length=50)
    explicit_urls: list[HttpUrl] = Field(default_factory=list, max_length=200)
    discovery_rules: list[DiscoveryRule] = Field(default_factory=list, max_length=20)
    max_pages: int = Field(default=50, ge=1, le=500)
    sync_interval_minutes: int | None = Field(default=None, ge=5, le=10080)
    tags: list[str] = Field(default_factory=list, max_length=20)


class CollectionPageResult(BaseModel):
    url: str
    source_id: str | None = None
    job_id: str | None = None
    depth: int
    discovered_from: str | None = None
    explicit: bool
    status: Literal["succeeded", "unchanged", "failed", "skipped"]
    document_version: int | None = None
    chunk_count: int = 0
    error: str | None = None


class CollectionSyncReport(BaseModel):
    collection_id: str
    name: str
    total: int
    succeeded: int
    unchanged: int
    failed: int
    skipped: int
    pages: list[CollectionPageResult]

