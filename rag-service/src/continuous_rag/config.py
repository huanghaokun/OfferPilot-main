from __future__ import annotations

import os
from dataclasses import dataclass
from pathlib import Path


@dataclass(frozen=True, slots=True)
class Settings:
    database_path: Path = Path("data/continuous-rag.db")
    embedding_provider: str = "hashing"
    embedding_base_url: str = "https://api.openai.com/v1"
    embedding_model: str = "text-embedding-3-small"
    embedding_api_key: str = ""
    embedding_device: str = "auto"
    embedding_batch_size: int = 32
    embedding_query_prefix: str = "为这个句子生成表示以用于检索相关文章："
    llm_base_url: str = "https://api.deepseek.com"
    llm_model: str = "deepseek-chat"
    llm_api_key: str = ""
    crawler_user_agent: str = "OfferPilotContinuousRAG/0.1 (+local educational project)"
    crawler_timeout_seconds: float = 15.0
    crawler_max_bytes: int = 2_000_000
    browser_fallback_domains: tuple[str, ...] = ("www.nowcoder.com",)
    browser_channel: str = "chrome"
    browser_wait_milliseconds: int = 1500
    chunk_max_chars: int = 900
    chunk_overlap_chars: int = 120

    @classmethod
    def from_env(cls) -> "Settings":
        return cls(
            database_path=Path(os.getenv("RAG_DATABASE_PATH", "data/continuous-rag.db")),
            embedding_provider=os.getenv("RAG_EMBEDDING_PROVIDER", "hashing").strip().lower(),
            embedding_base_url=os.getenv("RAG_EMBEDDING_BASE_URL", "https://api.openai.com/v1").rstrip("/"),
            embedding_model=os.getenv("RAG_EMBEDDING_MODEL", "text-embedding-3-small"),
            embedding_api_key=os.getenv("RAG_EMBEDDING_API_KEY", ""),
            embedding_device=os.getenv("RAG_EMBEDDING_DEVICE", "auto"),
            embedding_batch_size=int(os.getenv("RAG_EMBEDDING_BATCH_SIZE", "32")),
            embedding_query_prefix=os.getenv(
                "RAG_EMBEDDING_QUERY_PREFIX",
                "为这个句子生成表示以用于检索相关文章：",
            ),
            llm_base_url=os.getenv("RAG_LLM_BASE_URL", "https://api.deepseek.com").rstrip("/"),
            llm_model=os.getenv("RAG_LLM_MODEL", "deepseek-chat"),
            llm_api_key=os.getenv("RAG_LLM_API_KEY", ""),
            crawler_user_agent=os.getenv(
                "RAG_CRAWLER_USER_AGENT",
                "OfferPilotContinuousRAG/0.1 (+local educational project)",
            ),
            crawler_timeout_seconds=float(os.getenv("RAG_CRAWLER_TIMEOUT_SECONDS", "15")),
            crawler_max_bytes=int(os.getenv("RAG_CRAWLER_MAX_BYTES", "2000000")),
            browser_fallback_domains=tuple(
                value.strip().casefold()
                for value in os.getenv("RAG_BROWSER_FALLBACK_DOMAINS", "www.nowcoder.com").split(",")
                if value.strip()
            ),
            browser_channel=os.getenv("RAG_BROWSER_CHANNEL", "chrome"),
            browser_wait_milliseconds=int(os.getenv("RAG_BROWSER_WAIT_MILLISECONDS", "1500")),
            chunk_max_chars=int(os.getenv("RAG_CHUNK_MAX_CHARS", "900")),
            chunk_overlap_chars=int(os.getenv("RAG_CHUNK_OVERLAP_CHARS", "120")),
        )

