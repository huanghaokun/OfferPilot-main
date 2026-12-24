from __future__ import annotations

from .config import Settings
from .crawler import BrowserFallbackFetcher, SafeHTTPFetcher
from .database import Database
from .embeddings import HashingEmbedder, LocalTransformersEmbedder, OpenAICompatibleEmbedder
from .generator import GroundedGenerator
from .service import RAGService


def build_service(settings: Settings | None = None) -> RAGService:
    settings = settings or Settings.from_env()
    database = Database(settings.database_path)
    if settings.embedding_provider == "hashing":
        embedder = HashingEmbedder()
    elif settings.embedding_provider in {"local", "local-transformers", "transformers"}:
        embedder = LocalTransformersEmbedder(
            model_name=settings.embedding_model,
            device=settings.embedding_device,
            batch_size=settings.embedding_batch_size,
            query_prefix=settings.embedding_query_prefix,
        )
    elif settings.embedding_provider in {"openai", "openai-compatible"}:
        embedder = OpenAICompatibleEmbedder(
            base_url=settings.embedding_base_url,
            api_key=settings.embedding_api_key,
            model=settings.embedding_model,
        )
    else:
        raise ValueError(f"unsupported embedding provider: {settings.embedding_provider}")
    primary_fetcher = SafeHTTPFetcher(
        user_agent=settings.crawler_user_agent,
        timeout_seconds=settings.crawler_timeout_seconds,
        max_bytes=settings.crawler_max_bytes,
    )
    fetcher = BrowserFallbackFetcher(
        primary_fetcher,
        domains=settings.browser_fallback_domains,
        user_agent=settings.crawler_user_agent,
        timeout_seconds=settings.crawler_timeout_seconds,
        max_bytes=settings.crawler_max_bytes,
        channel=settings.browser_channel,
        wait_milliseconds=settings.browser_wait_milliseconds,
    )
    generator = GroundedGenerator(
        base_url=settings.llm_base_url,
        api_key=settings.llm_api_key,
        model=settings.llm_model,
    )
    return RAGService(
        database=database,
        fetcher=fetcher,
        embedder=embedder,
        generator=generator,
        chunk_max_chars=settings.chunk_max_chars,
        chunk_overlap_chars=settings.chunk_overlap_chars,
    )

