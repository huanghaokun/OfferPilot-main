from __future__ import annotations

import json
import sqlite3
import uuid
from contextlib import contextmanager
from datetime import UTC, datetime, timedelta
from pathlib import Path
from typing import Any, Iterator, Sequence

from .models import ChunkDraft, SourceCreate, SourceView, SyncJobView


def utc_now() -> str:
    return datetime.now(UTC).isoformat()


class Database:
    def __init__(self, path: Path) -> None:
        self.path = path

    def initialize(self) -> None:
        self.path.parent.mkdir(parents=True, exist_ok=True)
        with self.connect() as connection:
            connection.executescript(
                """
                PRAGMA journal_mode = WAL;
                PRAGMA foreign_keys = ON;
                CREATE TABLE IF NOT EXISTS sources (
                    id TEXT PRIMARY KEY,
                    name TEXT NOT NULL,
                    url TEXT NOT NULL UNIQUE,
                    canonical_url TEXT,
                    tags_json TEXT NOT NULL DEFAULT '[]',
                    enabled INTEGER NOT NULL DEFAULT 1,
                    sync_interval_minutes INTEGER,
                    next_sync_at TEXT,
                    etag TEXT,
                    last_modified TEXT,
                    content_hash TEXT,
                    embedding_model TEXT,
                    version INTEGER NOT NULL DEFAULT 0,
                    current_document_id TEXT,
                    status TEXT NOT NULL DEFAULT 'new',
                    last_synced_at TEXT,
                    error TEXT,
                    created_at TEXT NOT NULL,
                    updated_at TEXT NOT NULL
                );
                CREATE TABLE IF NOT EXISTS documents (
                    id TEXT PRIMARY KEY,
                    source_id TEXT NOT NULL REFERENCES sources(id),
                    version INTEGER NOT NULL,
                    title TEXT NOT NULL,
                    canonical_url TEXT NOT NULL,
                    content_hash TEXT NOT NULL,
                    fetched_at TEXT NOT NULL,
                    UNIQUE(source_id, version),
                    UNIQUE(source_id, content_hash)
                );
                CREATE TABLE IF NOT EXISTS chunks (
                    id TEXT PRIMARY KEY,
                    document_id TEXT NOT NULL REFERENCES documents(id) ON DELETE CASCADE,
                    source_id TEXT NOT NULL REFERENCES sources(id),
                    ordinal INTEGER NOT NULL,
                    heading TEXT NOT NULL,
                    text TEXT NOT NULL,
                    content_hash TEXT NOT NULL,
                    embedding_json TEXT NOT NULL,
                    embedding_model TEXT NOT NULL,
                    created_at TEXT NOT NULL,
                    UNIQUE(document_id, ordinal)
                );
                CREATE INDEX IF NOT EXISTS idx_chunks_source ON chunks(source_id);
                CREATE INDEX IF NOT EXISTS idx_chunks_document ON chunks(document_id);
                CREATE TABLE IF NOT EXISTS sync_jobs (
                    id TEXT PRIMARY KEY,
                    source_id TEXT NOT NULL REFERENCES sources(id),
                    status TEXT NOT NULL,
                    started_at TEXT,
                    finished_at TEXT,
                    document_version INTEGER,
                    chunk_count INTEGER NOT NULL DEFAULT 0,
                    error TEXT,
                    created_at TEXT NOT NULL
                );
                CREATE INDEX IF NOT EXISTS idx_sync_jobs_source ON sync_jobs(source_id, created_at DESC);
                CREATE TABLE IF NOT EXISTS knowledge_candidates (
                    id TEXT PRIMARY KEY,
                    canonical_title TEXT NOT NULL,
                    normalized_key TEXT NOT NULL UNIQUE,
                    category_path TEXT NOT NULL,
                    key_concepts_json TEXT NOT NULL DEFAULT '[]',
                    status TEXT NOT NULL CHECK(status IN ('pending_enrichment', 'published', 'merged', 'rejected')),
                    source_kind TEXT NOT NULL,
                    merged_into_id TEXT REFERENCES knowledge_candidates(id),
                    current_version INTEGER NOT NULL DEFAULT 0,
                    quality_score REAL NOT NULL DEFAULT 0,
                    heat_score REAL NOT NULL DEFAULT 0,
                    embedding_json TEXT,
                    embedding_model TEXT,
                    created_at TEXT NOT NULL,
                    updated_at TEXT NOT NULL
                );
                CREATE INDEX IF NOT EXISTS idx_knowledge_candidates_status
                    ON knowledge_candidates(status, category_path, heat_score DESC);
                CREATE TABLE IF NOT EXISTS knowledge_aliases (
                    id TEXT PRIMARY KEY,
                    candidate_id TEXT NOT NULL REFERENCES knowledge_candidates(id) ON DELETE CASCADE,
                    alias TEXT NOT NULL,
                    normalized_alias TEXT NOT NULL UNIQUE,
                    created_at TEXT NOT NULL
                );
                CREATE INDEX IF NOT EXISTS idx_knowledge_alias_candidate
                    ON knowledge_aliases(candidate_id);
                CREATE TABLE IF NOT EXISTS knowledge_mentions (
                    id TEXT PRIMARY KEY,
                    candidate_id TEXT NOT NULL REFERENCES knowledge_candidates(id) ON DELETE CASCADE,
                    source_id TEXT NOT NULL REFERENCES sources(id),
                    chunk_id TEXT NOT NULL REFERENCES chunks(id),
                    question_text TEXT NOT NULL,
                    question_fingerprint TEXT NOT NULL,
                    company TEXT,
                    mentioned_at TEXT NOT NULL,
                    created_at TEXT NOT NULL,
                    UNIQUE(candidate_id, source_id, question_fingerprint)
                );
                CREATE INDEX IF NOT EXISTS idx_knowledge_mentions_candidate
                    ON knowledge_mentions(candidate_id, mentioned_at DESC);
                CREATE TABLE IF NOT EXISTS knowledge_evidence (
                    id TEXT PRIMARY KEY,
                    candidate_id TEXT NOT NULL REFERENCES knowledge_candidates(id) ON DELETE CASCADE,
                    source_id TEXT NOT NULL REFERENCES sources(id),
                    chunk_id TEXT NOT NULL REFERENCES chunks(id),
                    document_version INTEGER NOT NULL,
                    locator TEXT NOT NULL,
                    evidence_role TEXT NOT NULL,
                    content_hash TEXT NOT NULL,
                    quality_score REAL NOT NULL,
                    created_at TEXT NOT NULL,
                    UNIQUE(candidate_id, chunk_id, content_hash)
                );
                CREATE INDEX IF NOT EXISTS idx_knowledge_evidence_candidate
                    ON knowledge_evidence(candidate_id, quality_score DESC);
                CREATE TABLE IF NOT EXISTS knowledge_versions (
                    candidate_id TEXT NOT NULL REFERENCES knowledge_candidates(id) ON DELETE CASCADE,
                    version INTEGER NOT NULL,
                    title TEXT NOT NULL,
                    content TEXT NOT NULL,
                    source_evidence_id TEXT NOT NULL REFERENCES knowledge_evidence(id),
                    content_hash TEXT NOT NULL,
                    created_at TEXT NOT NULL,
                    PRIMARY KEY(candidate_id, version)
                );
                CREATE TABLE IF NOT EXISTS knowledge_relations (
                    source_candidate_id TEXT NOT NULL REFERENCES knowledge_candidates(id) ON DELETE CASCADE,
                    target_candidate_id TEXT NOT NULL REFERENCES knowledge_candidates(id) ON DELETE CASCADE,
                    relation_type TEXT NOT NULL CHECK(relation_type IN ('related', 'prerequisite', 'contrast')),
                    score REAL NOT NULL DEFAULT 0,
                    created_at TEXT NOT NULL,
                    PRIMARY KEY(source_candidate_id, target_candidate_id, relation_type)
                );
                CREATE TABLE IF NOT EXISTS knowledge_deliveries (
                    id TEXT PRIMARY KEY,
                    learner_id TEXT NOT NULL,
                    learning_date TEXT NOT NULL,
                    topic_id TEXT NOT NULL DEFAULT '',
                    candidate_id TEXT NOT NULL REFERENCES knowledge_candidates(id),
                    selection_score REAL NOT NULL,
                    selected_at TEXT NOT NULL,
                    UNIQUE(learner_id, learning_date, topic_id)
                );
                CREATE INDEX IF NOT EXISTS idx_knowledge_deliveries_learner
                    ON knowledge_deliveries(learner_id, selected_at DESC);
                CREATE TABLE IF NOT EXISTS knowledge_ingestion_documents (
                    document_id TEXT PRIMARY KEY REFERENCES documents(id) ON DELETE CASCADE,
                    source_id TEXT NOT NULL REFERENCES sources(id),
                    candidate_count INTEGER NOT NULL,
                    mention_count INTEGER NOT NULL,
                    evidence_count INTEGER NOT NULL,
                    processed_at TEXT NOT NULL
                );
                """
            )
            _ensure_column(connection, "sources", "enabled", "INTEGER NOT NULL DEFAULT 1")
            _ensure_column(connection, "sources", "sync_interval_minutes", "INTEGER")
            _ensure_column(connection, "sources", "next_sync_at", "TEXT")
            _ensure_column(connection, "sources", "embedding_model", "TEXT")

    @contextmanager
    def connect(self) -> Iterator[sqlite3.Connection]:
        connection = sqlite3.connect(self.path, timeout=10)
        connection.row_factory = sqlite3.Row
        connection.execute("PRAGMA foreign_keys = ON")
        connection.execute("PRAGMA busy_timeout = 5000")
        try:
            yield connection
            connection.commit()
        except BaseException:
            connection.rollback()
            raise
        finally:
            connection.close()

    def create_source(self, value: SourceCreate) -> SourceView:
        now = utc_now()
        source_id = f"src_{uuid.uuid4().hex[:16]}"
        with self.connect() as connection:
            connection.execute(
                """INSERT INTO sources
                   (id, name, url, tags_json, enabled, sync_interval_minutes,
                    next_sync_at, created_at, updated_at)
                   VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)""",
                (
                    source_id,
                    value.name,
                    str(value.url),
                    json.dumps(value.tags, ensure_ascii=False),
                    int(value.enabled),
                    value.sync_interval_minutes,
                    now if value.enabled and value.sync_interval_minutes else None,
                    now,
                    now,
                ),
            )
        return self.get_source(source_id)

    def ensure_source(self, value: SourceCreate) -> tuple[SourceView, bool]:
        with self.connect() as connection:
            row = connection.execute("SELECT * FROM sources WHERE url = ?", (str(value.url),)).fetchone()
        if row is not None:
            return _source_view(row), False
        try:
            return self.create_source(value), True
        except sqlite3.IntegrityError:
            with self.connect() as connection:
                row = connection.execute("SELECT * FROM sources WHERE url = ?", (str(value.url),)).fetchone()
            if row is None:
                raise
            return _source_view(row), False

    def get_source(self, source_id: str) -> SourceView:
        with self.connect() as connection:
            row = connection.execute("SELECT * FROM sources WHERE id = ?", (source_id,)).fetchone()
        if row is None:
            raise KeyError(source_id)
        return _source_view(row)

    def get_source_record(self, source_id: str) -> dict[str, Any]:
        with self.connect() as connection:
            row = connection.execute("SELECT * FROM sources WHERE id = ?", (source_id,)).fetchone()
        if row is None:
            raise KeyError(source_id)
        return dict(row)

    def clear_source_cache_headers(self, source_id: str) -> None:
        with self.connect() as connection:
            cursor = connection.execute(
                "UPDATE sources SET etag = NULL, last_modified = NULL, updated_at = ? WHERE id = ?",
                (utc_now(), source_id),
            )
            if cursor.rowcount != 1:
                raise KeyError(source_id)

    def list_sources(self) -> list[SourceView]:
        with self.connect() as connection:
            rows = connection.execute("SELECT * FROM sources ORDER BY created_at").fetchall()
        return [_source_view(row) for row in rows]

    def create_sync_job(self, source_id: str) -> SyncJobView:
        self.get_source(source_id)
        job_id = f"job_{uuid.uuid4().hex[:16]}"
        with self.connect() as connection:
            active = connection.execute(
                "SELECT id FROM sync_jobs WHERE source_id = ? AND status IN ('queued', 'running')",
                (source_id,),
            ).fetchone()
            if active is not None:
                raise ValueError(f"source already has an active sync job: {active['id']}")
            connection.execute(
                "INSERT INTO sync_jobs (id, source_id, status, created_at) VALUES (?, ?, 'queued', ?)",
                (job_id, source_id, utc_now()),
            )
        return self.get_sync_job(job_id)

    def get_sync_job(self, job_id: str) -> SyncJobView:
        with self.connect() as connection:
            row = connection.execute("SELECT * FROM sync_jobs WHERE id = ?", (job_id,)).fetchone()
        if row is None:
            raise KeyError(job_id)
        return SyncJobView(**dict(row))

    def recover_sync_jobs(self) -> list[str]:
        """Requeue jobs interrupted by a process restart."""
        with self.connect() as connection:
            connection.execute(
                "UPDATE sync_jobs SET status = 'queued', started_at = NULL WHERE status = 'running'"
            )
            rows = connection.execute(
                "SELECT id FROM sync_jobs WHERE status = 'queued' ORDER BY created_at"
            ).fetchall()
        return [str(row["id"]) for row in rows]

    def due_source_ids(self, *, limit: int = 20) -> list[str]:
        with self.connect() as connection:
            rows = connection.execute(
                """SELECT s.id FROM sources s
                   WHERE s.enabled = 1
                     AND s.sync_interval_minutes IS NOT NULL
                     AND (s.next_sync_at IS NULL OR s.next_sync_at <= ?)
                     AND NOT EXISTS (
                         SELECT 1 FROM sync_jobs j
                         WHERE j.source_id = s.id AND j.status IN ('queued', 'running')
                     )
                   ORDER BY COALESCE(s.next_sync_at, s.created_at)
                   LIMIT ?""",
                (utc_now(), limit),
            ).fetchall()
        return [str(row["id"]) for row in rows]

    def mark_job_running(self, job_id: str) -> None:
        with self.connect() as connection:
            cursor = connection.execute(
                "UPDATE sync_jobs SET status = 'running', started_at = ? WHERE id = ? AND status = 'queued'",
                (utc_now(), job_id),
            )
            if cursor.rowcount != 1:
                raise ValueError(f"job is not queued: {job_id}")

    def mark_job_failed(self, job_id: str, error: str) -> None:
        error = error[:1000]
        with self.connect() as connection:
            row = connection.execute(
                """SELECT j.source_id, s.sync_interval_minutes
                   FROM sync_jobs j JOIN sources s ON s.id = j.source_id WHERE j.id = ?""",
                (job_id,),
            ).fetchone()
            if row is None:
                raise KeyError(job_id)
            connection.execute(
                "UPDATE sync_jobs SET status = 'failed', finished_at = ?, error = ? WHERE id = ?",
                (utc_now(), error, job_id),
            )
            connection.execute(
                """UPDATE sources SET status = 'failed', error = ?, next_sync_at = ?,
                   updated_at = ? WHERE id = ?""",
                (
                    error,
                    _next_sync_at(5 if row["sync_interval_minutes"] is not None else None),
                    utc_now(),
                    row["source_id"],
                ),
            )

    def mark_job_unchanged(
        self,
        job_id: str,
        source_id: str,
        *,
        etag: str | None,
        last_modified: str | None,
    ) -> None:
        now = utc_now()
        with self.connect() as connection:
            version_row = connection.execute(
                "SELECT version, sync_interval_minutes FROM sources WHERE id = ?", (source_id,)
            ).fetchone()
            version = int(version_row["version"])
            next_sync_at = _next_sync_at(version_row["sync_interval_minutes"])
            connection.execute(
                """UPDATE sources SET status = 'ready', etag = COALESCE(?, etag),
                   last_modified = COALESCE(?, last_modified), last_synced_at = ?, error = NULL,
                   next_sync_at = ?,
                   updated_at = ? WHERE id = ?""",
                (etag, last_modified, now, next_sync_at, now, source_id),
            )
            connection.execute(
                """UPDATE sync_jobs SET status = 'unchanged', finished_at = ?,
                   document_version = ? WHERE id = ?""",
                (now, version, job_id),
            )

    def replace_current_embeddings(
        self,
        *,
        job_id: str,
        source_id: str,
        chunk_ids: Sequence[str],
        embeddings: Sequence[Sequence[float]],
        embedding_model: str,
    ) -> None:
        if len(chunk_ids) != len(embeddings) or not chunk_ids:
            raise ValueError("current chunks and replacement embeddings must have the same non-zero length")
        now = utc_now()
        with self.connect() as connection:
            connection.execute("BEGIN IMMEDIATE")
            source = connection.execute(
                "SELECT version, current_document_id FROM sources WHERE id = ?", (source_id,)
            ).fetchone()
            if source is None or source["current_document_id"] is None:
                raise ValueError("source has no current document to re-embed")
            current_ids = {
                str(row["id"])
                for row in connection.execute(
                    "SELECT id FROM chunks WHERE document_id = ?", (source["current_document_id"],)
                )
            }
            if set(chunk_ids) != current_ids:
                raise ValueError("replacement chunk set does not match the current document")
            for chunk_id, vector in zip(chunk_ids, embeddings, strict=True):
                connection.execute(
                    """UPDATE chunks SET embedding_json = ?, embedding_model = ?
                       WHERE id = ? AND document_id = ?""",
                    (json.dumps(list(vector)), embedding_model, chunk_id, source["current_document_id"]),
                )
            connection.execute(
                """UPDATE sources SET embedding_model = ?, status = 'ready', error = NULL,
                   updated_at = ? WHERE id = ?""",
                (embedding_model, now, source_id),
            )
            connection.execute(
                """UPDATE sync_jobs SET status = 'succeeded', finished_at = ?,
                   document_version = ?, chunk_count = ? WHERE id = ?""",
                (now, int(source["version"]), len(chunk_ids), job_id),
            )

    def activate_document(
        self,
        *,
        job_id: str,
        source_id: str,
        title: str,
        canonical_url: str,
        content_hash: str,
        etag: str | None,
        last_modified: str | None,
        chunks: Sequence[ChunkDraft],
        embeddings: Sequence[Sequence[float]],
        embedding_model: str,
    ) -> tuple[int, str]:
        if len(chunks) != len(embeddings):
            raise ValueError("chunk and embedding counts differ")
        document_id = f"doc_{uuid.uuid4().hex[:16]}"
        now = utc_now()
        with self.connect() as connection:
            connection.execute("BEGIN IMMEDIATE")
            row = connection.execute(
                "SELECT version, content_hash, sync_interval_minutes FROM sources WHERE id = ?", (source_id,)
            ).fetchone()
            if row is None:
                raise KeyError(source_id)
            if row["content_hash"] == content_hash:
                connection.execute(
                    "UPDATE sync_jobs SET status = 'unchanged', finished_at = ?, document_version = ? WHERE id = ?",
                    (now, int(row["version"]), job_id),
                )
                return int(row["version"]), str(connection.execute(
                    "SELECT current_document_id FROM sources WHERE id = ?", (source_id,)
                ).fetchone()[0])
            version = int(row["version"]) + 1
            next_sync_at = _next_sync_at(row["sync_interval_minutes"])
            connection.execute(
                """INSERT INTO documents
                   (id, source_id, version, title, canonical_url, content_hash, fetched_at)
                   VALUES (?, ?, ?, ?, ?, ?, ?)""",
                (document_id, source_id, version, title, canonical_url, content_hash, now),
            )
            for chunk, vector in zip(chunks, embeddings, strict=True):
                chunk_id = f"chk_{uuid.uuid4().hex[:16]}"
                connection.execute(
                    """INSERT INTO chunks
                       (id, document_id, source_id, ordinal, heading, text, content_hash,
                        embedding_json, embedding_model, created_at)
                       VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)""",
                    (
                        chunk_id,
                        document_id,
                        source_id,
                        chunk.ordinal,
                        chunk.heading,
                        chunk.text,
                        chunk.content_hash,
                        json.dumps(list(vector)),
                        embedding_model,
                        now,
                    ),
                )
            connection.execute(
                """UPDATE sources SET canonical_url = ?, etag = ?, last_modified = ?,
                   content_hash = ?, version = ?, current_document_id = ?, status = 'ready',
                   last_synced_at = ?, embedding_model = ?, error = NULL,
                   next_sync_at = ?,
                   updated_at = ? WHERE id = ?""",
                (
                    canonical_url,
                    etag,
                    last_modified,
                    content_hash,
                    version,
                    document_id,
                    now,
                    embedding_model,
                    next_sync_at,
                    now,
                    source_id,
                ),
            )
            connection.execute(
                """UPDATE sync_jobs SET status = 'succeeded', finished_at = ?,
                   document_version = ?, chunk_count = ? WHERE id = ?""",
                (now, version, len(chunks), job_id),
            )
        return version, document_id

    def current_version_fingerprint(
        self, source_ids: Sequence[str] = ()
    ) -> tuple[tuple[str, str, int, str], ...]:
        clauses = ["current_document_id IS NOT NULL"]
        parameters: list[Any] = []
        if source_ids:
            placeholders = ",".join("?" for _ in source_ids)
            clauses.append(f"id IN ({placeholders})")
            parameters.extend(source_ids)
        query = f"""
            SELECT id, current_document_id, version, COALESCE(embedding_model, '') AS embedding_model
            FROM sources
            WHERE {' AND '.join(clauses)}
            ORDER BY id
        """
        with self.connect() as connection:
            rows = connection.execute(query, parameters).fetchall()
        return tuple(
            (str(r["id"]), str(r["current_document_id"]), int(r["version"]), str(r["embedding_model"]))
            for r in rows
        )

    def current_chunks(
        self, source_ids: Sequence[str] = (), *, include_embeddings: bool = True
    ) -> list[dict[str, Any]]:
        clauses = ["c.document_id = s.current_document_id"]
        parameters: list[Any] = []
        if source_ids:
            placeholders = ",".join("?" for _ in source_ids)
            clauses.append(f"c.source_id IN ({placeholders})")
            parameters.extend(source_ids)
        chunk_columns = "c.*" if include_embeddings else """
            c.id, c.document_id, c.source_id, c.ordinal, c.heading, c.text,
            c.content_hash, c.embedding_model, c.created_at
        """
        query = f"""
            SELECT {chunk_columns}, d.version AS document_version, d.title, d.canonical_url,
                   s.name AS source_name, s.url AS source_url
            FROM chunks c
            JOIN sources s ON s.id = c.source_id
            JOIN documents d ON d.id = c.document_id
            WHERE {' AND '.join(clauses)}
            ORDER BY c.source_id, c.ordinal
        """
        with self.connect() as connection:
            rows = connection.execute(query, parameters).fetchall()
        result = []
        for row in rows:
            value = dict(row)
            if "embedding_json" in value:
                value["embedding"] = json.loads(value.pop("embedding_json"))
            result.append(value)
        return result


def _source_view(row: sqlite3.Row) -> SourceView:
    data = dict(row)
    return SourceView(
        id=data["id"],
        name=data["name"],
        url=data["url"],
        canonical_url=data["canonical_url"],
        version=data["version"],
        status=data["status"],
        enabled=bool(data["enabled"]),
        sync_interval_minutes=data["sync_interval_minutes"],
        next_sync_at=data["next_sync_at"],
        embedding_model=data["embedding_model"],
        current_document_id=data["current_document_id"],
        last_synced_at=data["last_synced_at"],
        error=data["error"],
        tags=json.loads(data["tags_json"] or "[]"),
    )


def _ensure_column(connection: sqlite3.Connection, table: str, name: str, definition: str) -> None:
    columns = {str(row["name"]) for row in connection.execute(f"PRAGMA table_info({table})")}
    if name not in columns:
        connection.execute(f"ALTER TABLE {table} ADD COLUMN {name} {definition}")


def _next_sync_at(interval_minutes: int | None) -> str | None:
    if interval_minutes is None:
        return None
    return (datetime.now(UTC) + timedelta(minutes=int(interval_minutes))).isoformat()

