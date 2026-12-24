from __future__ import annotations

from pathlib import Path

import pytest

from continuous_rag.collection import CollectionSynchronizer
from continuous_rag.crawler import CrawlError, FetchResult
from continuous_rag.database import Database
from continuous_rag.embeddings import HashingEmbedder
from continuous_rag.generator import GroundedGenerator
from continuous_rag.models import CollectionManifest
from continuous_rag.service import RAGService


def page(title: str, body: str, links: list[str] | None = None) -> bytes:
    anchors = "".join(f'<a href="{url}">next</a>' for url in links or [])
    return (
        f"<html><head><title>{title}</title></head><body><main><h1>{title}</h1>"
        f"<p>{body}</p>{anchors}</main></body></html>"
    ).encode()


class MappingFetcher:
    def __init__(self, pages: dict[str, bytes | Exception]) -> None:
        self.pages = pages

    async def fetch(self, url: str, *, etag: str | None = None, last_modified: str | None = None):
        value = self.pages[url]
        if isinstance(value, Exception):
            raise value
        return FetchResult(
            url=url,
            status_code=200,
            body=value,
            content_type="text/html; charset=utf-8",
            etag=None,
            last_modified=None,
        )


def make_service(tmp_path: Path, pages: dict[str, bytes | Exception]) -> RAGService:
    return RAGService(
        database=Database(tmp_path / "collection.db"),
        fetcher=MappingFetcher(pages),
        embedder=HashingEmbedder(64),
        generator=GroundedGenerator(base_url="https://example.com", api_key="", model="test"),
        chunk_max_chars=500,
        chunk_overlap_chars=20,
    )


@pytest.mark.asyncio
async def test_collection_discovers_only_allowed_links(tmp_path: Path) -> None:
    first = "https://docs.example.com/guide/first"
    second = "https://docs.example.com/guide/second"
    outside = "https://outside.example.net/private"
    service = make_service(
        tmp_path,
        {
            first: page(
                "First",
                "Agent state and tools form a deterministic execution loop. " * 3,
                [second, outside, "mailto:author@example.com"],
            ),
            second: page("Second", "Retrieval uses evidence, citations, and explicit failure boundaries. " * 3),
        },
    )
    service.database.initialize()
    manifest = CollectionManifest.model_validate(
        {
            "id": "agent-guides",
            "name": "Agent Guides",
            "seed_urls": [first],
            "discovery_rules": [
                {"domain": "docs.example.com", "path_prefixes": ["/guide/"], "max_depth": 1}
            ],
            "max_pages": 10,
        }
    )

    report = await CollectionSynchronizer(service).sync(manifest)

    assert report.total == 2
    assert report.succeeded == 2
    assert {page.url for page in report.pages} == {first, second}
    assert all("outside.example.net" not in page.url for page in report.pages)


@pytest.mark.asyncio
async def test_collection_isolates_page_failure(tmp_path: Path) -> None:
    good = "https://docs.example.com/guide/good"
    bad = "https://docs.example.com/guide/bad"
    service = make_service(
        tmp_path,
        {
            good: page("Good", "A sufficiently long and useful interview engineering article. " * 4),
            bad: CrawlError("upstream timeout"),
        },
    )
    service.database.initialize()
    manifest = CollectionManifest.model_validate(
        {
            "id": "failure-isolation",
            "name": "Failure Isolation",
            "seed_urls": [good],
            "explicit_urls": [bad],
            "max_pages": 10,
        }
    )

    report = await CollectionSynchronizer(service).sync(manifest)

    assert report.succeeded == 1
    assert report.failed == 1
    assert report.total == 2

