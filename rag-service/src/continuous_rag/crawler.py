from __future__ import annotations

import asyncio
import ipaddress
import socket
from dataclasses import dataclass
from typing import Protocol
from urllib.parse import urljoin, urlsplit
from urllib.robotparser import RobotFileParser

import httpx
from bs4 import BeautifulSoup


class CrawlError(RuntimeError):
    pass


class BlockedURLError(CrawlError):
    pass


class RobotsDeniedError(CrawlError):
    pass


@dataclass(frozen=True, slots=True)
class FetchResult:
    url: str
    status_code: int
    body: bytes | None
    content_type: str | None
    etag: str | None
    last_modified: str | None
    not_modified: bool = False


class Fetcher(Protocol):
    async def fetch(
        self,
        url: str,
        *,
        etag: str | None = None,
        last_modified: str | None = None,
    ) -> FetchResult: ...


class SafeHTTPFetcher:
    def __init__(
        self,
        *,
        user_agent: str,
        timeout_seconds: float,
        max_bytes: int,
        max_redirects: int = 5,
        obey_robots: bool = True,
    ) -> None:
        self.user_agent = user_agent
        self.timeout_seconds = timeout_seconds
        self.max_bytes = max_bytes
        self.max_redirects = max_redirects
        self.obey_robots = obey_robots

    async def fetch(
        self,
        url: str,
        *,
        etag: str | None = None,
        last_modified: str | None = None,
    ) -> FetchResult:
        await validate_public_url(url)
        async with httpx.AsyncClient(
            timeout=self.timeout_seconds,
            headers={"User-Agent": self.user_agent, "Accept": "text/html,application/xhtml+xml"},
            follow_redirects=False,
        ) as client:
            if self.obey_robots and not await self._allowed_by_robots(client, url):
                raise RobotsDeniedError(f"robots.txt denies crawling {url}")
            current_url = url
            headers: dict[str, str] = {}
            if etag:
                headers["If-None-Match"] = etag
            if last_modified:
                headers["If-Modified-Since"] = last_modified
            for _ in range(self.max_redirects + 1):
                await validate_public_url(current_url)
                async with client.stream("GET", current_url, headers=headers) as response:
                    if response.status_code in {301, 302, 303, 307, 308}:
                        location = response.headers.get("location")
                        if not location:
                            raise CrawlError("redirect response is missing Location")
                        current_url = urljoin(current_url, location)
                        headers = {}
                        continue
                    if response.status_code == 304:
                        return FetchResult(
                            url=str(response.url),
                            status_code=304,
                            body=None,
                            content_type=response.headers.get("content-type"),
                            etag=response.headers.get("etag") or etag,
                            last_modified=response.headers.get("last-modified") or last_modified,
                            not_modified=True,
                        )
                    if response.status_code != 200:
                        raise CrawlError(f"upstream returned HTTP {response.status_code}")
                    content_type = response.headers.get("content-type", "")
                    if "text/html" not in content_type and "application/xhtml+xml" not in content_type:
                        raise CrawlError(f"unsupported content type: {content_type or 'missing'}")
                    declared = response.headers.get("content-length")
                    if declared and int(declared) > self.max_bytes:
                        raise CrawlError(f"response exceeds {self.max_bytes} bytes")
                    body = bytearray()
                    async for part in response.aiter_bytes():
                        body.extend(part)
                        if len(body) > self.max_bytes:
                            raise CrawlError(f"response exceeds {self.max_bytes} bytes")
                    return FetchResult(
                        url=str(response.url),
                        status_code=200,
                        body=bytes(body),
                        content_type=content_type,
                        etag=response.headers.get("etag"),
                        last_modified=response.headers.get("last-modified"),
                    )
            raise CrawlError(f"too many redirects (>{self.max_redirects})")

    async def _allowed_by_robots(self, client: httpx.AsyncClient, url: str) -> bool:
        parts = urlsplit(url)
        robots_url = f"{parts.scheme}://{parts.netloc}/robots.txt"
        try:
            await validate_public_url(robots_url)
            response = await client.get(robots_url)
        except (httpx.HTTPError, CrawlError):
            return True
        if response.status_code in {401, 403}:
            return False
        if response.status_code < 200 or response.status_code >= 300:
            return True
        parser = RobotFileParser()
        parser.set_url(robots_url)
        parser.parse(response.text.splitlines())
        return parser.can_fetch(self.user_agent, url)


async def validate_public_url(url: str) -> None:
    parts = urlsplit(url)
    if parts.scheme not in {"http", "https"}:
        raise BlockedURLError("only http and https URLs are allowed")
    if parts.username or parts.password:
        raise BlockedURLError("credentials in URLs are not allowed")
    if not parts.hostname:
        raise BlockedURLError("URL hostname is required")
    try:
        addresses = await asyncio.to_thread(_resolve_addresses, parts.hostname, parts.port, parts.scheme)
    except socket.gaierror as exc:
        raise CrawlError(f"DNS resolution failed for {parts.hostname}") from exc
    if not addresses:
        raise CrawlError(f"DNS resolution returned no address for {parts.hostname}")
    for address in addresses:
        ip = ipaddress.ip_address(address)
        if not ip.is_global:
            raise BlockedURLError(f"non-public address is blocked: {ip}")


def _resolve_addresses(hostname: str, port: int | None, scheme: str) -> set[str]:
    service = port or (443 if scheme == "https" else 80)
    return {item[4][0] for item in socket.getaddrinfo(hostname, service, type=socket.SOCK_STREAM)}


class BrowserFallbackFetcher:
    """Use a real browser only when configured domains return an empty JS shell."""

    def __init__(
        self,
        primary: Fetcher,
        *,
        domains: tuple[str, ...],
        user_agent: str,
        timeout_seconds: float,
        max_bytes: int,
        channel: str = "chrome",
        wait_milliseconds: int = 1500,
        minimum_visible_characters: int = 200,
    ) -> None:
        self.primary = primary
        self.domains = {domain.casefold() for domain in domains}
        self.user_agent = user_agent
        self.timeout_seconds = timeout_seconds
        self.max_bytes = max_bytes
        self.channel = channel
        self.wait_milliseconds = wait_milliseconds
        self.minimum_visible_characters = minimum_visible_characters

    async def fetch(
        self,
        url: str,
        *,
        etag: str | None = None,
        last_modified: str | None = None,
    ) -> FetchResult:
        result = await self.primary.fetch(url, etag=etag, last_modified=last_modified)
        if result.not_modified or result.body is None:
            return result
        hostname = (urlsplit(result.url).hostname or "").casefold()
        if hostname not in self.domains or _visible_text_length(result.body) >= self.minimum_visible_characters:
            return result
        rendered = await self._render(result.url)
        return FetchResult(
            url=result.url,
            status_code=200,
            body=rendered,
            content_type="text/html; charset=utf-8",
            etag=result.etag,
            last_modified=result.last_modified,
        )

    async def _render(self, url: str) -> bytes:
        try:
            from playwright.async_api import TimeoutError as PlaywrightTimeoutError
            from playwright.async_api import async_playwright
        except ImportError as exc:
            raise CrawlError("browser fallback requires: pip install -e '.[browser]'") from exc
        await validate_public_url(url)
        async with async_playwright() as playwright:
            browser_type = playwright.chromium
            launch_options: dict[str, object] = {"headless": True}
            if self.channel:
                launch_options["channel"] = self.channel
            browser = await browser_type.launch(**launch_options)
            try:
                context = await browser.new_context(user_agent=self.user_agent, locale="zh-CN")
                page = await context.new_page()

                async def route_request(route) -> None:
                    request = route.request
                    if request.resource_type in {"image", "media", "font"}:
                        await route.abort()
                        return
                    request_url = request.url
                    if request_url.startswith(("data:", "blob:", "about:")):
                        await route.continue_()
                        return
                    try:
                        await validate_public_url(request_url)
                    except CrawlError:
                        await route.abort()
                        return
                    await route.continue_()

                await page.route("**/*", route_request)
                response = await page.goto(
                    url,
                    wait_until="domcontentloaded",
                    timeout=int(self.timeout_seconds * 1000),
                )
                if response is None or response.status >= 400:
                    status = response.status if response is not None else "missing"
                    raise CrawlError(f"browser navigation failed with status {status}")
                try:
                    await page.wait_for_load_state(
                        "networkidle", timeout=int(self.timeout_seconds * 1000)
                    )
                except PlaywrightTimeoutError:
                    pass
                await page.wait_for_timeout(self.wait_milliseconds)
                body = (await page.content()).encode("utf-8")
                if len(body) > self.max_bytes:
                    raise CrawlError(f"rendered response exceeds {self.max_bytes} bytes")
                if _visible_text_length(body) < self.minimum_visible_characters:
                    raise CrawlError("browser-rendered page still contains too little visible text")
                return body
            finally:
                await browser.close()


def _visible_text_length(body: bytes) -> int:
    soup = BeautifulSoup(body, "html.parser")
    for element in soup.select("script, style, noscript"):
        element.decompose()
    return len(soup.get_text(" ", strip=True))

