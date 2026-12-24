from __future__ import annotations

from collections import deque
from pathlib import PurePosixPath
from urllib.parse import parse_qsl, urlencode, urlsplit, urlunsplit

from .models import (
    CollectionManifest,
    CollectionPageResult,
    CollectionSyncReport,
    DiscoveryRule,
    SourceCreate,
)
from .parser import parse_html
from .service import RAGService


class CollectionSynchronizer:
    def __init__(self, service: RAGService) -> None:
        self.service = service

    async def sync(
        self, manifest: CollectionManifest, *, force_refresh: bool = False
    ) -> CollectionSyncReport:
        queue: deque[tuple[str, int, str | None, bool, bool]] = deque()
        for url in manifest.seed_urls:
            queue.append((normalize_url(str(url)), 0, None, True, True))
        for url in manifest.explicit_urls:
            queue.append((normalize_url(str(url)), 0, None, True, False))
        seen: set[str] = set()
        pages: list[CollectionPageResult] = []

        while queue and len(pages) < manifest.max_pages:
            url, depth, discovered_from, explicit, discoverable = queue.popleft()
            if url in seen:
                continue
            seen.add(url)
            if not explicit and _matching_rule(url, manifest.discovery_rules, depth) is None:
                pages.append(
                    CollectionPageResult(
                        url=url,
                        depth=depth,
                        discovered_from=discovered_from,
                        explicit=False,
                        status="skipped",
                        error="URL is outside collection discovery rules",
                    )
                )
                continue
            source, _ = self.service.database.ensure_source(
                SourceCreate(
                    name=_source_name(manifest.name, url),
                    url=url,
                    tags=list(dict.fromkeys([*manifest.tags, f"collection:{manifest.id}"])),
                    sync_interval_minutes=manifest.sync_interval_minutes,
                )
            )
            if force_refresh:
                self.service.database.clear_source_cache_headers(source.id)
            job = await self.service.sync_now(source.id)
            pages.append(
                CollectionPageResult(
                    url=url,
                    source_id=source.id,
                    job_id=job.id,
                    depth=depth,
                    discovered_from=discovered_from,
                    explicit=explicit,
                    status=job.status,
                    document_version=job.document_version,
                    chunk_count=job.chunk_count,
                    error=job.error,
                )
            )
            rule = _matching_rule(url, manifest.discovery_rules, depth)
            if job.status not in {"succeeded", "unchanged"} or not discoverable or rule is None:
                continue
            if depth >= rule.max_depth:
                continue
            try:
                fetched = await self.service.fetcher.fetch(url)
                if fetched.body is None:
                    continue
                document = parse_html(fetched.body, fetched.url, fetched.content_type)
            except Exception:
                continue
            for link in document.links:
                try:
                    normalized = normalize_url(link)
                except ValueError:
                    continue
                if normalized in seen:
                    continue
                if _matching_rule(normalized, manifest.discovery_rules, depth + 1) is None:
                    continue
                queue.append((normalized, depth + 1, url, False, True))

        counts = {status: 0 for status in ("succeeded", "unchanged", "failed", "skipped")}
        for page in pages:
            counts[page.status] += 1
        return CollectionSyncReport(
            collection_id=manifest.id,
            name=manifest.name,
            total=len(pages),
            succeeded=counts["succeeded"],
            unchanged=counts["unchanged"],
            failed=counts["failed"],
            skipped=counts["skipped"],
            pages=pages,
        )


def normalize_url(value: str) -> str:
    parts = urlsplit(value.strip())
    if parts.scheme.casefold() not in {"http", "https"} or not parts.hostname:
        raise ValueError(f"unsupported collection URL: {value}")
    hostname = parts.hostname.casefold()
    port = parts.port
    netloc = hostname
    if port and not ((parts.scheme.casefold() == "http" and port == 80) or (parts.scheme.casefold() == "https" and port == 443)):
        netloc = f"{hostname}:{port}"
    path = parts.path or "/"
    query = urlencode(
        [(key, item) for key, item in parse_qsl(parts.query, keep_blank_values=True) if not key.casefold().startswith("utm_")]
    )
    return urlunsplit((parts.scheme.casefold(), netloc, path, query, ""))


def _matching_rule(url: str, rules: list[DiscoveryRule], depth: int) -> DiscoveryRule | None:
    parts = urlsplit(url)
    hostname = (parts.hostname or "").casefold()
    for rule in rules:
        if hostname != rule.domain.casefold() or depth > rule.max_depth:
            continue
        if any(parts.path.startswith(prefix) for prefix in rule.path_prefixes):
            return rule
    return None


def _source_name(collection_name: str, url: str) -> str:
    parts = urlsplit(url)
    path = PurePosixPath(parts.path)
    slug = path.stem
    if slug.casefold() in {"index", "detail"}:
        slug = path.parent.name
    return f"{collection_name} - {parts.hostname} - {slug}"[:120]

