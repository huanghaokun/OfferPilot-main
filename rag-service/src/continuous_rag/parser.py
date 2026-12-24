from __future__ import annotations

import re
from urllib.parse import urljoin, urlsplit

from bs4 import BeautifulSoup, Tag

from .models import ParsedDocument, ParsedSection


_WHITESPACE = re.compile(r"[\t\r\f\v ]+")
_BLANK_LINES = re.compile(r"\n{3,}")


def parse_html(body: bytes, fetched_url: str, content_type: str | None = None) -> ParsedDocument:
    encoding = _charset_from_content_type(content_type) or "utf-8"
    html = body.decode(encoding, errors="replace")
    soup = BeautifulSoup(html, "html.parser")
    links = sorted(
        {
            urljoin(fetched_url, str(anchor.get("href")))
            for anchor in soup.select("a[href]")
            if str(anchor.get("href", "")).strip()
        }
    )
    if (urlsplit(fetched_url).hostname or "").casefold().endswith("nowcoder.com"):
        return _parse_nowcoder(soup, fetched_url, links)
    for element in soup.select("script, style, noscript, svg, canvas, nav, footer, aside, form"):
        element.decompose()
    canonical = soup.select_one("link[rel~='canonical'][href]")
    canonical_url = urljoin(fetched_url, canonical.get("href")) if canonical else fetched_url
    title = _clean_text(soup.title.get_text(" ", strip=True) if soup.title else "Untitled")
    root = soup.select_one("main, article, [role='main'], .content, .markdown-body") or soup.body or soup
    sections: list[ParsedSection] = []
    heading = title
    buffer: list[str] = []

    def flush() -> None:
        text = _clean_text("\n".join(buffer))
        if text:
            sections.append(ParsedSection(heading=heading, text=text))
        buffer.clear()

    for node in root.descendants:
        if not isinstance(node, Tag):
            continue
        if node.name in {"h1", "h2", "h3", "h4"}:
            flush()
            heading = _clean_text(node.get_text(" ", strip=True)) or title
        elif node.name in {"p", "li", "pre", "blockquote", "table"}:
            if node.find_parent({"p", "li", "pre", "blockquote", "table"}) is not None:
                continue
            value = _clean_text(node.get_text(" ", strip=True))
            if value:
                buffer.append(value)
    flush()
    if not sections:
        text = _clean_text(root.get_text("\n", strip=True))
        if text:
            sections = [ParsedSection(heading=title, text=text)]
    combined = "\n\n".join(f"{item.heading}\n{item.text}" for item in sections)
    if len(combined) < 80:
        raise ValueError("page contains too little useful text")
    return ParsedDocument(
        title=title,
        canonical_url=canonical_url,
        sections=sections,
        text=combined,
        links=links,
    )


def _parse_nowcoder(soup: BeautifulSoup, fetched_url: str, links: list[str]) -> ParsedDocument:
    canonical = soup.select_one("link[rel~='canonical'][href]")
    canonical_url = urljoin(fetched_url, canonical.get("href")) if canonical else fetched_url
    raw_title = soup.title.get_text(" ", strip=True) if soup.title else "牛客面试经历"
    title = _clean_text(re.sub(r"[_-]?牛客网\s*$", "", raw_title)).strip() or "牛客面试经历"
    body_text = _clean_text((soup.body or soup).get_text("\n", strip=True))
    start = body_text.find(title)
    if start < 0:
        raise ValueError("Nowcoder page did not render the article body")
    article = body_text[start + len(title) :].strip()
    for marker in (
        "全部评论",
        "相关推荐",
        "一键发评",
        "全站热榜",
        "点赞成功",
        "转发到动态",
        "真题解析",
        "邀请牛友回答",
    ):
        position = article.find(marker)
        if position >= 0:
            article = article[:position].strip()
    if len(article) < 80:
        raise ValueError("Nowcoder page contains too little rendered interview content")
    sections = _split_numbered_interview_questions(title, article)
    if not sections:
        sections = [ParsedSection(heading=title, text=article)]
    combined = "\n\n".join(f"{section.heading}\n{section.text}" for section in sections)
    return ParsedDocument(
        title=title,
        canonical_url=canonical_url,
        sections=sections,
        text=combined,
        links=links,
    )


def _split_numbered_interview_questions(title: str, article: str) -> list[ParsedSection]:
    matches = list(
        re.finditer(
            r"(?:^|[\n.!?。！？；;])\s*(\d{1,3})[.、．]\s*",
            article,
            re.MULTILINE,
        )
    )
    if len(matches) < 3:
        return []
    sections: list[ParsedSection] = []
    for index, match in enumerate(matches):
        end = matches[index + 1].start(1) if index + 1 < len(matches) else len(article)
        question = article[match.end() : end].strip()
        question = re.split(r"\n?#", question, maxsplit=1)[0].strip()
        if not question:
            continue
        number = match.group(1)
        sections.append(
            ParsedSection(
                heading=f"{title} - Q{number}：{question}",
                text=f"来源于《{title}》的面试问题：{question}",
            )
        )
    return sections


def _charset_from_content_type(content_type: str | None) -> str | None:
    if not content_type:
        return None
    match = re.search(r"charset=([^;\s]+)", content_type, re.IGNORECASE)
    return match.group(1).strip('"\'') if match else None


def _clean_text(value: str) -> str:
    lines = [_WHITESPACE.sub(" ", line).strip() for line in value.splitlines()]
    return _BLANK_LINES.sub("\n\n", "\n".join(line for line in lines if line)).strip()

