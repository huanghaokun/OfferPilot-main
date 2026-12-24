from __future__ import annotations

import hashlib
import re

from .models import ChunkDraft, ParsedDocument


_SENTENCE_END = re.compile(r"(?<=[。！？!?；;\.])")


def chunk_document(
    document: ParsedDocument,
    *,
    max_chars: int = 900,
    overlap_chars: int = 120,
    min_chars: int = 30,
    contextual_prefix: bool = False,
) -> list[ChunkDraft]:
    if max_chars < 100:
        raise ValueError("max_chars must be at least 100")
    if overlap_chars < 0 or overlap_chars >= max_chars:
        raise ValueError("overlap_chars must be in [0, max_chars)")
    chunks: list[ChunkDraft] = []
    doc_title = document.title.strip()
    for section in document.sections:
        prefix = ""
        effective_max = max_chars
        if contextual_prefix:
            sec_heading = section.heading.strip()
            if doc_title and sec_heading and sec_heading != doc_title:
                prefix = f"[文档: {doc_title} | 章节: {sec_heading}]\n"
            elif doc_title:
                prefix = f"[文档: {doc_title}]\n"
            effective_max = max(100, max_chars - len(prefix))
        pieces = _split_section(section.text, max_chars=effective_max, overlap_chars=min(overlap_chars, effective_max - 1))
        for piece in pieces:
            normalized = piece.strip()
            if len(f"{section.heading}{normalized}") < min_chars:
                continue
            final_text = f"{prefix}{normalized}" if prefix else normalized
            chunks.append(
                ChunkDraft(
                    ordinal=len(chunks),
                    heading=section.heading,
                    text=final_text,
                    content_hash=hashlib.sha256(final_text.encode("utf-8")).hexdigest(),
                )
            )
    if not chunks:
        raise ValueError("document produced no chunks")
    return chunks


def chunk_document_fixed(
    document: ParsedDocument,
    *,
    chunk_size: int = 500,
    overlap_chars: int = 50,
    min_chars: int = 30,
) -> list[ChunkDraft]:
    """Fixed-length sliding-window baseline chunker (ignores section headings)."""
    if chunk_size < 100:
        raise ValueError("chunk_size must be at least 100")
    if overlap_chars < 0 or overlap_chars >= chunk_size:
        raise ValueError("overlap_chars must be in [0, chunk_size)")
    full_text = "\n\n".join(s.text.strip() for s in document.sections if s.text.strip())
    if not full_text:
        raise ValueError("document produced no chunks")
    step = chunk_size - overlap_chars
    chunks: list[ChunkDraft] = []
    for start in range(0, len(full_text), step):
        piece = full_text[start : start + chunk_size].strip()
        if len(piece) < min_chars:
            continue
        chunks.append(
            ChunkDraft(
                ordinal=len(chunks),
                heading=document.title.strip() or "Fixed Chunk",
                text=piece,
                content_hash=hashlib.sha256(piece.encode("utf-8")).hexdigest(),
            )
        )
        if start + chunk_size >= len(full_text):
            break
    if not chunks:
        raise ValueError("document produced no chunks")
    return chunks


def _split_section(text: str, *, max_chars: int, overlap_chars: int) -> list[str]:
    if len(text) <= max_chars:
        return [text]
    sentences = [part.strip() for part in _SENTENCE_END.split(text) if part.strip()]
    if not sentences:
        sentences = [text]
    output: list[str] = []
    current = ""
    for sentence in sentences:
        while len(sentence) > max_chars:
            if current:
                output.append(current)
                current = ""
            output.append(sentence[:max_chars])
            sentence = sentence[max_chars - overlap_chars :]
        candidate = f"{current}{sentence}"
        if current and len(candidate) > max_chars:
            output.append(current)
            overlap = current[-overlap_chars:] if overlap_chars else ""
            current = f"{overlap}{sentence}"
        else:
            current = candidate
    if current:
        output.append(current)
    return output

