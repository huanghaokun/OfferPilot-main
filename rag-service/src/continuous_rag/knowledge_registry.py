from __future__ import annotations

import hashlib
import json
import math
import re
import uuid
from dataclasses import dataclass
from datetime import UTC, date as calendar_date, datetime
from typing import Any, Sequence

from .database import Database, utc_now
from .embeddings import Embedder, cosine_similarity, tokenize
from .retrieval import _bm25


PENDING = "pending_enrichment"
PUBLISHED = "published"

_QUESTION_ONLY_SOURCE = re.compile(r"^来源于《.+》的面试问题[：:]", re.DOTALL)
_QUESTION_HEADING = re.compile(r"(?:^|\s|-)Q\d+[：:]", re.IGNORECASE)
_QUESTION_PREFIX = re.compile(r"^来源于《.+》的面试问题[：:]\s*", re.DOTALL)
_QUESTION_NUMBER = re.compile(r"^.*?\s-\sQ\d+[：:]\s*", re.IGNORECASE | re.DOTALL)
_PUNCTUATION = re.compile(r"[^0-9a-zA-Z\u3400-\u9fff+#]+")

_CANONICAL_RULES: list[tuple[tuple[str, ...], str, str]] = [
    (("redis", "stream"), "Redis Stream 消息队列机制", "Backend / Redis / Stream"),
    (("ai coding", "质量"), "AI Coding 生成代码质量评估", "AI Engineering / Evaluation"),
    (("agent", "超时"), "Agent 超时控制", "Agent / Reliability / Timeout"),
    (("agent", "timeout"), "Agent 超时控制", "Agent / Reliability / Timeout"),
    (("agent", "失败"), "Agent 失败恢复", "Agent / Reliability / Recovery"),
    (("agent", "故障"), "Agent 失败恢复", "Agent / Reliability / Recovery"),
    (("agent", "恢复"), "Agent 失败恢复", "Agent / Reliability / Recovery"),
    (("prompt", "injection"), "Prompt Injection 防护", "Agent / Security / Prompt Injection"),
    (("提示词", "注入"), "Prompt Injection 防护", "Agent / Security / Prompt Injection"),
    (("rag", "评测"), "RAG 检索效果评测", "RAG / Evaluation"),
    (("rag", "引用"), "RAG 引用真实性校验", "RAG / Grounding"),
]

_CONCEPT_TERMS = (
    "agent", "redis", "stream", "rag", "prompt", "injection", "ai coding", "超时", "失败",
    "恢复", "重试", "幂等", "评测", "质量", "引用", "召回", "消费者组", "安全", "权限",
)


@dataclass(slots=True)
class CandidateDraft:
    canonical_title: str
    normalized_key: str
    category_path: str
    key_concepts: list[str]
    aliases: list[str]
    source_kind: str
    original_text: str


@dataclass(slots=True)
class IngestionReport:
    source_id: str
    document_id: str
    candidate_count: int = 0
    created_count: int = 0
    merged_count: int = 0
    mention_count: int = 0
    evidence_count: int = 0
    published_count: int = 0


def is_learning_chunk(chunk: dict[str, Any]) -> bool:
    text = str(chunk.get("text") or "").strip()
    heading = str(chunk.get("heading") or "").strip()
    if not text or len(text) < 24:
        return False
    if _QUESTION_ONLY_SOURCE.match(text):
        return False
    if _QUESTION_HEADING.search(heading) and len(text) < 180:
        return False
    question_marks = text.count("?") + text.count("？")
    declarative_marks = sum(text.count(mark) for mark in ("。", ".", "!", "！", ";", "；"))
    if question_marks > 0 and declarative_marks == 0 and len(text) < 180:
        return False
    return True


def extract_candidate(chunk: dict[str, Any]) -> CandidateDraft | None:
    text = str(chunk.get("text") or "").strip()
    heading = str(chunk.get("heading") or "").strip()
    if not text:
        return None
    question_signal = bool(_QUESTION_ONLY_SOURCE.match(text))
    if question_signal:
        original = _QUESTION_PREFIX.sub("", text).strip()
        source_kind = "interview_experience"
    elif is_learning_chunk(chunk):
        original = heading or _first_sentence(text)
        source_kind = "foundation_article"
    else:
        return None
    canonical_title, category = _canonicalize(original)
    if len(canonical_title) < 2:
        return None
    aliases = _unique_strings([canonical_title, _clean_question(original)])
    return CandidateDraft(
        canonical_title=canonical_title,
        normalized_key=normalize_key(canonical_title),
        category_path=category,
        key_concepts=_key_concepts(canonical_title),
        aliases=aliases,
        source_kind=source_kind,
        original_text=original,
    )


def normalize_key(value: str) -> str:
    return _PUNCTUATION.sub("", value.casefold())


class KnowledgeRegistry:
    def __init__(self, database: Database, embedder: Embedder) -> None:
        self.database = database
        self.embedder = embedder
        self.semantic_enabled = not embedder.model.startswith("hashing-")

    async def ingest_source(self, source_id: str, *, force: bool = False) -> IngestionReport:
        chunks = self.database.current_chunks([source_id], include_embeddings=False)
        if not chunks:
            raise KeyError(f"source has no current chunks: {source_id}")
        document_id = str(chunks[0]["document_id"])
        if not force and self._document_processed(document_id):
            return IngestionReport(source_id=source_id, document_id=document_id)
        if force:
            with self.database.connect() as connection:
                connection.execute("DELETE FROM knowledge_ingestion_documents WHERE document_id = ?", (document_id,))
        source = self.database.get_source(source_id)
        report = IngestionReport(source_id=source_id, document_id=document_id)
        for chunk in chunks:
            draft = extract_candidate(chunk)
            if draft is None:
                continue
            report.candidate_count += 1
            candidate, created, _ = await self._resolve_candidate(draft)
            candidate_id = str(candidate["id"])
            report.created_count += int(created)
            report.merged_count += int(not created)
            self._upsert_aliases(candidate_id, draft.aliases)
            if draft.source_kind == "interview_experience":
                if self._add_mention(candidate_id, source, chunk, draft.original_text):
                    report.mention_count += 1
                    self._recompute_heat(candidate_id)
            else:
                evidence_id, inserted, published = self._add_evidence(candidate, source, chunk)
                if inserted:
                    report.evidence_count += 1
                if published:
                    report.published_count += 1
        with self.database.connect() as connection:
            connection.execute(
                """INSERT OR REPLACE INTO knowledge_ingestion_documents
                   (document_id, source_id, candidate_count, mention_count, evidence_count, processed_at)
                   VALUES (?, ?, ?, ?, ?, ?)""",
                (document_id, source_id, report.candidate_count, report.mention_count, report.evidence_count, utc_now()),
            )
        return report

    async def rebuild_current(self) -> list[IngestionReport]:
        reports: list[IngestionReport] = []
        for source in self.database.list_sources():
            if not source.current_document_id:
                continue
            try:
                reports.append(await self.ingest_source(source.id))
            except Exception:
                continue
        return reports

    def stats(self) -> dict[str, Any]:
        with self.database.connect() as connection:
            status_rows = connection.execute(
                "SELECT status, COUNT(*) count FROM knowledge_candidates GROUP BY status"
            ).fetchall()
            mentions = connection.execute("SELECT COUNT(*) count FROM knowledge_mentions").fetchone()["count"]
            aliases = connection.execute("SELECT COUNT(*) count FROM knowledge_aliases").fetchone()["count"]
            evidence = connection.execute("SELECT COUNT(*) count FROM knowledge_evidence").fetchone()["count"]
            relations = connection.execute("SELECT COUNT(*) count FROM knowledge_relations").fetchone()["count"]
        return {
            "statuses": {str(row["status"]): int(row["count"]) for row in status_rows},
            "mentions": int(mentions), "aliases": int(aliases), "evidence": int(evidence),
            "relations": int(relations), "semanticDedupEnabled": self.semantic_enabled,
            "embeddingModel": self.embedder.model,
        }

    def published_topics(self) -> list[dict[str, Any]]:
        with self.database.connect() as connection:
            rows = connection.execute(
                """SELECT s.id, s.name, s.tags_json, COUNT(DISTINCT c.id) point_count
                   FROM sources s
                   JOIN knowledge_evidence e ON e.source_id = s.id
                   JOIN knowledge_candidates c ON c.id = e.candidate_id AND c.status = 'published'
                   WHERE s.enabled = 1
                   GROUP BY s.id, s.name, s.tags_json
                   ORDER BY s.name"""
            ).fetchall()
        return [
            {
                "id": f"rag:{row['id']}", "name": row["name"],
                "description": f"治理后可学习知识点 {row['point_count']} 个。",
                "sourceCount": 1, "chunkCount": int(row["point_count"]),
                "tags": json.loads(row["tags_json"] or "[]"),
            }
            for row in rows
        ]

    def select_daily(
        self,
        learning_date: str,
        *,
        topic_id: str = "",
        learner_id: str = "anonymous",
        recent_point_ids: Sequence[str] = (),
        weak_topics: Sequence[str] = (),
    ) -> dict[str, Any]:
        parsed_date = calendar_date.fromisoformat(learning_date)
        source_id = topic_id.removeprefix("rag:") if topic_id else ""
        learner_id = learner_id.strip() or "anonymous"
        with self.database.connect() as connection:
            delivered = connection.execute(
                """SELECT candidate_id FROM knowledge_deliveries
                   WHERE learner_id = ? AND learning_date = ? AND topic_id = ?""",
                (learner_id, learning_date, topic_id),
            ).fetchone()
            if delivered is not None:
                return self._candidate_bundle(connection, str(delivered["candidate_id"]), source_id)
            parameters: list[Any] = []
            source_clause = ""
            if source_id:
                source_clause = "AND EXISTS (SELECT 1 FROM knowledge_evidence se WHERE se.candidate_id = c.id AND se.source_id = ?)"
                parameters.append(source_id)
            rows = connection.execute(
                f"""SELECT c.* FROM knowledge_candidates c
                    WHERE c.status = 'published' {source_clause}
                    ORDER BY c.id""",
                parameters,
            ).fetchall()
            if not rows:
                raise KeyError("no published knowledge points are available")
            delivery_rows = connection.execute(
                """SELECT candidate_id, MAX(learning_date) last_date, COUNT(*) delivery_count
                   FROM knowledge_deliveries WHERE learner_id = ? GROUP BY candidate_id""",
                (learner_id,),
            ).fetchall()
            history = {str(row["candidate_id"]): row for row in delivery_rows}
            recent = set(recent_point_ids)
            candidates = [row for row in rows if str(row["id"]) not in recent]
            due = [row for row in candidates if _is_due(parsed_date, history.get(str(row["id"])))]
            pool = due or candidates or list(rows)
            weak = {value.casefold() for value in weak_topics}
            scored: list[tuple[float, str, Any]] = []
            for row in pool:
                candidate_id = str(row["id"])
                item_history = history.get(candidate_id)
                weakness = 1.0 if any(value in str(row["category_path"]).casefold() for value in weak) else 0.0
                uncovered = 1.0 if item_history is None else 0.0
                spaced = _spaced_score(parsed_date, item_history)
                heat = min(1.0, float(row["heat_score"]))
                freshness = _freshness_score(str(row["updated_at"]), parsed_date)
                jitter = int.from_bytes(hashlib.sha256(f"{learning_date}:{learner_id}:{candidate_id}".encode()).digest()[:2], "big") / 65535 * 0.001
                score = 0.35 * weakness + 0.25 * uncovered + 0.15 * spaced + 0.15 * heat + 0.10 * freshness + jitter
                scored.append((score, candidate_id, row))
            score, candidate_id, _ = max(scored, key=lambda item: (item[0], item[1]))
            connection.execute(
                """INSERT OR IGNORE INTO knowledge_deliveries
                   (id, learner_id, learning_date, topic_id, candidate_id, selection_score, selected_at)
                   VALUES (?, ?, ?, ?, ?, ?, ?)""",
                (f"delivery_{uuid.uuid4().hex[:16]}", learner_id, learning_date, topic_id, candidate_id, score, utc_now()),
            )
            return self._candidate_bundle(connection, candidate_id, source_id)

    async def _resolve_candidate(self, draft: CandidateDraft) -> tuple[dict[str, Any], bool, str]:
        rows = self._candidate_rows()
        exact = next((row for row in rows if row["normalized_key"] == draft.normalized_key), None)
        if exact is not None:
            return exact, False, "normalized_key"
        with self.database.connect() as connection:
            placeholders = ",".join("?" for _ in draft.aliases)
            normalized_aliases = [normalize_key(value) for value in draft.aliases]
            alias = None
            if normalized_aliases:
                placeholders = ",".join("?" for _ in normalized_aliases)
                alias = connection.execute(
                    f"""SELECT c.* FROM knowledge_aliases a JOIN knowledge_candidates c ON c.id = a.candidate_id
                        WHERE a.normalized_alias IN ({placeholders}) LIMIT 1""",
                    normalized_aliases,
                ).fetchone()
            if alias is not None:
                return dict(alias), False, "alias"
        related_id: str | None = None
        if rows:
            scores = _bm25(tokenize(draft.canonical_title), [tokenize(str(row["canonical_title"])) for row in rows])
            ranked = sorted(zip(scores, rows, strict=True), key=lambda item: item[0], reverse=True)[:5]
            for score, row in ranked:
                if score <= 0:
                    continue
                similarity = _token_jaccard(draft.canonical_title, str(row["canonical_title"]))
                if similarity >= 0.86 and _same_boundary(draft, row):
                    return row, False, "bm25"
                incoming = set(draft.key_concepts)
                existing = set(json.loads(row.get("key_concepts_json") or "[]"))
                if incoming & existing and not _same_boundary(draft, row):
                    related_id = str(row["id"])
            if self.semantic_enabled and ranked:
                query_vector = await self.embedder.embed_query(_embedding_text(draft))
                best: tuple[float, dict[str, Any]] | None = None
                for _, row in ranked:
                    raw = row.get("embedding_json")
                    if not raw or row.get("embedding_model") != self.embedder.model:
                        continue
                    score = cosine_similarity(query_vector, json.loads(raw))
                    if best is None or score > best[0]:
                        best = (score, row)
                if best and best[0] >= 0.92 and _same_boundary(draft, best[1]):
                    return best[1], False, "semantic"
                if best and best[0] >= 0.82:
                    related_id = str(best[1]["id"])
        candidate_id = f"kp_{uuid.uuid4().hex[:16]}"
        embedding: list[float] | None = None
        if self.semantic_enabled:
            embedding = await self.embedder.embed_query(_embedding_text(draft))
        now = utc_now()
        with self.database.connect() as connection:
            connection.execute(
                """INSERT INTO knowledge_candidates
                   (id, canonical_title, normalized_key, category_path, key_concepts_json, status,
                    source_kind, embedding_json, embedding_model, created_at, updated_at)
                   VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)""",
                (
                    candidate_id, draft.canonical_title, draft.normalized_key, draft.category_path,
                    json.dumps(draft.key_concepts, ensure_ascii=False), PENDING, draft.source_kind,
                    json.dumps(embedding) if embedding is not None else None,
                    self.embedder.model if embedding is not None else None, now, now,
                ),
            )
        created = self._candidate(candidate_id)
        if related_id:
            self._add_relation(candidate_id, related_id, "related", 0.82)
        return created, True, "related" if related_id else "new"

    def _candidate_rows(self) -> list[dict[str, Any]]:
        with self.database.connect() as connection:
            rows = connection.execute(
                "SELECT * FROM knowledge_candidates WHERE status IN ('pending_enrichment', 'published')"
            ).fetchall()
        return [dict(row) for row in rows]

    def _candidate(self, candidate_id: str) -> dict[str, Any]:
        with self.database.connect() as connection:
            row = connection.execute("SELECT * FROM knowledge_candidates WHERE id = ?", (candidate_id,)).fetchone()
        if row is None:
            raise KeyError(candidate_id)
        return dict(row)

    def _upsert_aliases(self, candidate_id: str, aliases: Sequence[str]) -> None:
        with self.database.connect() as connection:
            for alias in aliases:
                normalized = normalize_key(alias)
                if not normalized:
                    continue
                connection.execute(
                    """INSERT OR IGNORE INTO knowledge_aliases
                       (id, candidate_id, alias, normalized_alias, created_at) VALUES (?, ?, ?, ?, ?)""",
                    (f"alias_{uuid.uuid4().hex[:16]}", candidate_id, alias, normalized, utc_now()),
                )

    def _add_mention(self, candidate_id: str, source: Any, chunk: dict[str, Any], question: str) -> bool:
        fingerprint = hashlib.sha256(normalize_key(question).encode()).hexdigest()
        with self.database.connect() as connection:
            cursor = connection.execute(
                """INSERT OR IGNORE INTO knowledge_mentions
                   (id, candidate_id, source_id, chunk_id, question_text, question_fingerprint,
                    company, mentioned_at, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)""",
                (
                    f"mention_{uuid.uuid4().hex[:16]}", candidate_id, source.id, chunk["id"], question,
                    fingerprint, _company_name(str(chunk.get("title") or source.name)), utc_now(), utc_now(),
                ),
            )
        return cursor.rowcount == 1

    def _add_evidence(self, candidate: dict[str, Any], source: Any, chunk: dict[str, Any]) -> tuple[str, bool, bool]:
        candidate_id = str(candidate["id"])
        content = str(chunk["text"]).strip()
        quality = _evidence_quality(content)
        content_hash = hashlib.sha256(content.encode()).hexdigest()
        evidence_id = f"evidence_{uuid.uuid4().hex[:16]}"
        locator = f"{chunk.get('canonical_url') or source.url}#chunk={chunk['id']}&version={chunk['document_version']}"
        with self.database.connect() as connection:
            cursor = connection.execute(
                """INSERT OR IGNORE INTO knowledge_evidence
                   (id, candidate_id, source_id, chunk_id, document_version, locator, evidence_role,
                    content_hash, quality_score, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)""",
                (
                    evidence_id, candidate_id, source.id, chunk["id"], chunk["document_version"], locator,
                    "learning_evidence", content_hash, quality, utc_now(),
                ),
            )
            inserted = cursor.rowcount == 1
            if not inserted:
                existing = connection.execute(
                    """SELECT id FROM knowledge_evidence
                       WHERE candidate_id = ? AND chunk_id = ? AND content_hash = ?""",
                    (candidate_id, chunk["id"], content_hash),
                ).fetchone()
                evidence_id = str(existing["id"])
            current = connection.execute(
                "SELECT status, current_version, quality_score FROM knowledge_candidates WHERE id = ?",
                (candidate_id,),
            ).fetchone()
            published = False
            if quality >= 0.45 and (int(current["current_version"]) == 0 or quality > float(current["quality_score"])):
                version = int(current["current_version"]) + 1
                connection.execute(
                    """INSERT INTO knowledge_versions
                       (candidate_id, version, title, content, source_evidence_id, content_hash, created_at)
                       VALUES (?, ?, ?, ?, ?, ?, ?)""",
                    (candidate_id, version, candidate["canonical_title"], content, evidence_id, content_hash, utc_now()),
                )
                connection.execute(
                    """UPDATE knowledge_candidates SET status = 'published', current_version = ?,
                       quality_score = ?, updated_at = ? WHERE id = ?""",
                    (version, quality, utc_now(), candidate_id),
                )
                published = str(current["status"]) != PUBLISHED
        return evidence_id, inserted, published

    def _recompute_heat(self, candidate_id: str) -> float:
        with self.database.connect() as connection:
            rows = connection.execute(
                "SELECT source_id, company, mentioned_at FROM knowledge_mentions WHERE candidate_id = ?",
                (candidate_id,),
            ).fetchall()
            now = datetime.now(UTC)
            recent = [row for row in rows if (now - _parse_time(str(row["mentioned_at"]))).days <= 30]
            source_count = len({str(row["source_id"]) for row in recent})
            company_count = len({str(row["company"]) for row in recent if row["company"]})
            newest_days = min(((now - _parse_time(str(row["mentioned_at"]))).days for row in rows), default=365)
            heat = (
                0.35 * min(1.0, math.log1p(len(recent)) / math.log(11))
                + 0.25 * min(1.0, source_count / 10)
                + 0.20 * min(1.0, company_count / 10)
                + 0.20 * math.exp(-newest_days / 30)
            )
            connection.execute(
                "UPDATE knowledge_candidates SET heat_score = ?, updated_at = ? WHERE id = ?",
                (heat, utc_now(), candidate_id),
            )
        return heat

    def _add_relation(self, source_id: str, target_id: str, relation: str, score: float) -> None:
        if source_id == target_id:
            return
        left, right = sorted((source_id, target_id))
        with self.database.connect() as connection:
            connection.execute(
                """INSERT OR IGNORE INTO knowledge_relations
                   (source_candidate_id, target_candidate_id, relation_type, score, created_at)
                   VALUES (?, ?, ?, ?, ?)""",
                (left, right, relation, score, utc_now()),
            )

    def _document_processed(self, document_id: str) -> bool:
        with self.database.connect() as connection:
            row = connection.execute(
                "SELECT 1 FROM knowledge_ingestion_documents WHERE document_id = ?", (document_id,)
            ).fetchone()
        return row is not None

    def _candidate_bundle(self, connection: Any, candidate_id: str, source_id: str) -> dict[str, Any]:
        candidate = connection.execute(
            "SELECT * FROM knowledge_candidates WHERE id = ? AND status = 'published'", (candidate_id,)
        ).fetchone()
        if candidate is None:
            raise KeyError(candidate_id)
        parameters: list[Any] = [candidate_id]
        source_clause = ""
        if source_id:
            source_clause = "AND e.source_id = ?"
            parameters.append(source_id)
        evidence = connection.execute(
            f"""SELECT e.*, s.name source_name, s.url source_url, d.title document_title
                FROM knowledge_evidence e
                JOIN sources s ON s.id = e.source_id
                JOIN chunks ch ON ch.id = e.chunk_id
                JOIN documents d ON d.id = ch.document_id
                WHERE e.candidate_id = ? {source_clause}
                ORDER BY e.quality_score DESC, e.created_at DESC LIMIT 1""",
            parameters,
        ).fetchone()
        if evidence is None:
            raise KeyError(f"candidate has no evidence in requested source: {candidate_id}")
        version = connection.execute(
            """SELECT * FROM knowledge_versions WHERE candidate_id = ? AND version = ?""",
            (candidate_id, candidate["current_version"]),
        ).fetchone()
        return {"candidate": dict(candidate), "evidence": dict(evidence), "version": dict(version)}


def _canonicalize(value: str) -> tuple[str, str]:
    cleaned = _clean_question(value)
    folded = cleaned.casefold()
    for keywords, title, category in _CANONICAL_RULES:
        if all(keyword.casefold() in folded for keyword in keywords):
            return title, category
    title = cleaned
    for prefix in ("请介绍", "请说明", "请谈谈", "谈谈", "讲讲", "详细讲讲", "什么是", "如何理解"):
        if title.startswith(prefix):
            title = title[len(prefix):].strip(" ：:")
            break
    for suffix in ("是什么", "怎么做", "如何实现", "有哪些", "吗"):
        if title.endswith(suffix):
            title = title[: -len(suffix)].strip()
            break
    title = title.strip("？?。.!！：: ")[:100] or cleaned[:100]
    return title, _infer_category(title)


def _clean_question(value: str) -> str:
    value = _QUESTION_NUMBER.sub("", value.strip())
    return re.sub(r"\s+", " ", value).strip(" -—：:")


def _infer_category(value: str) -> str:
    folded = value.casefold()
    if "redis" in folded:
        return "Backend / Redis"
    if "rag" in folded or "检索" in value:
        return "RAG"
    if "agent" in folded or "智能体" in value:
        return "Agent"
    if any(word in value for word in ("评测", "质量", "指标")):
        return "AI Engineering / Evaluation"
    return "Engineering / General"


def _key_concepts(value: str) -> list[str]:
    folded = value.casefold()
    result = [term for term in _CONCEPT_TERMS if term in folded]
    if result:
        return result
    return sorted({token for token in tokenize(value) if 2 <= len(token) <= 24})[:8]


def _same_boundary(draft: CandidateDraft, row: dict[str, Any]) -> bool:
    existing = set(json.loads(row.get("key_concepts_json") or "[]"))
    incoming = set(draft.key_concepts)
    if not incoming or not existing:
        return _token_jaccard(draft.canonical_title, str(row["canonical_title"])) >= 0.86
    timeout = {"超时", "timeout"}
    failure = {"失败", "故障", "恢复"}
    if bool(incoming & timeout) != bool(existing & timeout) and (incoming | existing) & failure:
        return False
    return len(incoming & existing) / max(1, len(incoming | existing)) >= 0.33


def _token_jaccard(left: str, right: str) -> float:
    left_set, right_set = set(tokenize(left)), set(tokenize(right))
    return len(left_set & right_set) / max(1, len(left_set | right_set))


def _embedding_text(draft: CandidateDraft) -> str:
    return f"{draft.category_path}\n{draft.canonical_title}\n{' '.join(draft.key_concepts)}"


def _evidence_quality(content: str) -> float:
    length_score = min(1.0, len(content) / 500)
    structure = 1.0 if any(mark in content for mark in ("。", ".", "；", ";")) else 0.0
    mechanism = 1.0 if any(word in content for word in ("因为", "通过", "机制", "流程", "原理", "therefore", "because")) else 0.0
    boundary = 1.0 if any(word in content for word in ("边界", "限制", "不适用", "风险", "但是", "however")) else 0.0
    return round(0.25 + 0.25 * length_score + 0.20 * structure + 0.20 * mechanism + 0.10 * boundary, 6)


def _first_sentence(value: str) -> str:
    return re.split(r"[。！？!?\n]", value, maxsplit=1)[0].strip()[:100]


def _unique_strings(values: Sequence[str]) -> list[str]:
    result: list[str] = []
    seen: set[str] = set()
    for value in values:
        normalized = normalize_key(value)
        if normalized and normalized not in seen:
            seen.add(normalized)
            result.append(value)
    return result


def _company_name(value: str) -> str:
    return re.split(r"[-—【（(]", value, maxsplit=1)[0].strip()[:80]


def _parse_time(value: str) -> datetime:
    parsed = datetime.fromisoformat(value)
    return parsed if parsed.tzinfo else parsed.replace(tzinfo=UTC)


def _is_due(today: calendar_date, history: Any | None, interval_days: int = 7) -> bool:
    if history is None:
        return True
    return (today - calendar_date.fromisoformat(str(history["last_date"]))).days >= interval_days


def _spaced_score(today: calendar_date, history: Any | None, interval_days: int = 7) -> float:
    if history is None:
        return 1.0
    days = max(0, (today - calendar_date.fromisoformat(str(history["last_date"]))).days)
    return min(1.0, days / interval_days)


def _freshness_score(updated_at: str, today: calendar_date) -> float:
    updated = _parse_time(updated_at).date()
    return math.exp(-max(0, (today - updated).days) / 180)
