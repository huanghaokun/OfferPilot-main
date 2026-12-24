from __future__ import annotations

from contextlib import asynccontextmanager
from dataclasses import asdict
import logging
import re
import secrets
import time

from fastapi import FastAPI, HTTPException, Query, Request, Response, status

from .factory import build_service
from .models import (
    AnswerRequest,
    AnswerResponse,
    CatalogKnowledgePoint,
    CatalogTopic,
    RetrievalHit,
    RetrievalRequest,
    SourceCreate,
    SourceView,
    SyncJobView,
)


service = build_service()


@asynccontextmanager
async def lifespan(_: FastAPI):
    await service.start()
    try:
        yield
    finally:
        await service.stop()


app = FastAPI(title="Continuous RAG", version="0.1.0", lifespan=lifespan)

_TRACEPARENT_RE = re.compile(r"^00-([0-9a-fA-F]{32})-([0-9a-fA-F]{16})-([0-9a-fA-F]{2})$")
_logger = logging.getLogger("continuous_rag.trace")


@app.middleware("http")
async def w3c_trace_context_middleware(request: Request, call_next):
    raw = (request.headers.get("traceparent") or "").strip()
    match = _TRACEPARENT_RE.match(raw)
    if match and match.group(1) != "0" * 32 and match.group(2) != "0" * 16:
        trace_id = match.group(1).lower()
        parent_span_id = match.group(2).lower()
        flags = match.group(3).lower()
    else:
        trace_id = secrets.token_hex(16)
        parent_span_id = ""
        flags = "01"
    span_id = secrets.token_hex(8)
    request.state.trace_id = trace_id
    request.state.span_id = span_id
    request.state.parent_span_id = parent_span_id

    started = time.perf_counter()
    response = await call_next(request)
    duration_ms = int((time.perf_counter() - started) * 1000)

    response.headers["X-Trace-ID"] = trace_id
    response.headers["traceparent"] = f"00-{trace_id}-{span_id}-{flags}"
    _logger.info(
        "http_request trace_id=%s span_id=%s parent_span_id=%s method=%s path=%s status=%s duration_ms=%s",
        trace_id,
        span_id,
        parent_span_id,
        request.method,
        request.url.path,
        response.status_code,
        duration_ms,
    )
    return response


@app.get("/health/live")
def live() -> dict[str, str]:
    return {"status": "alive"}


@app.get("/health/ready")
def ready(response: Response) -> dict[str, str]:
    try:
        service.database.initialize()
        service.database.list_sources()
    except Exception:
        response.status_code = status.HTTP_503_SERVICE_UNAVAILABLE
        return {"status": "not_ready"}
    return {"status": "ready"}


@app.post("/v1/sources", response_model=SourceView, status_code=status.HTTP_201_CREATED)
def create_source(request: SourceCreate) -> SourceView:
    try:
        return service.create_source(request)
    except Exception as exc:
        raise HTTPException(status_code=409, detail=str(exc)) from exc


@app.get("/v1/sources", response_model=list[SourceView])
def list_sources() -> list[SourceView]:
    return service.source_views()


@app.get("/v1/catalog/topics", response_model=list[CatalogTopic])
def catalog_topics() -> list[CatalogTopic]:
    return service.catalog_topics()


@app.get("/v1/catalog/daily", response_model=CatalogKnowledgePoint)
def catalog_daily(
    date: str,
    topic_id: str = "",
    learner_id: str = "anonymous",
    recent_point_id: list[str] = Query(default=[]),
    weak_topic: list[str] = Query(default=[]),
) -> CatalogKnowledgePoint:
    try:
        return service.daily_knowledge_point(
            date,
            topic_id,
            learner_id=learner_id,
            recent_point_ids=recent_point_id,
            weak_topics=weak_topic,
        )
    except ValueError as exc:
        raise HTTPException(status_code=400, detail=str(exc)) from exc
    except KeyError as exc:
        raise HTTPException(status_code=404, detail=str(exc)) from exc


@app.get("/v1/knowledge/stats")
def knowledge_stats() -> dict:
    return service.registry.stats()


@app.post("/v1/knowledge/rebuild")
async def rebuild_knowledge_registry(force: bool = False) -> dict:
    reports = await service.rebuild_knowledge_registry(force=force)
    return {"sources": [asdict(report) for report in reports], "stats": service.registry.stats()}


@app.post("/v1/sources/{source_id}/sync", response_model=SyncJobView, status_code=status.HTTP_202_ACCEPTED)
async def sync_source(source_id: str) -> SyncJobView:
    try:
        return service.enqueue_sync(source_id)
    except KeyError as exc:
        raise HTTPException(status_code=404, detail="source not found") from exc
    except ValueError as exc:
        raise HTTPException(status_code=409, detail=str(exc)) from exc


@app.get("/v1/sync-jobs/{job_id}", response_model=SyncJobView)
def get_sync_job(job_id: str) -> SyncJobView:
    try:
        return service.database.get_sync_job(job_id)
    except KeyError as exc:
        raise HTTPException(status_code=404, detail="sync job not found") from exc


@app.post("/v1/retrieve", response_model=list[RetrievalHit])
async def retrieve(request: RetrievalRequest) -> list[RetrievalHit]:
    return await service.retrieve(
        request.query, top_k=request.top_k, source_ids=request.source_ids, mode=request.mode
    )


@app.post("/v1/answer", response_model=AnswerResponse)
async def answer(request: AnswerRequest) -> AnswerResponse:
    try:
        return await service.answer(
            request.query,
            top_k=request.top_k,
            source_ids=request.source_ids,
            use_llm=request.use_llm,
            mode=request.mode,
        )
    except Exception as exc:
        raise HTTPException(status_code=502, detail=f"grounded generation failed: {exc}") from exc

