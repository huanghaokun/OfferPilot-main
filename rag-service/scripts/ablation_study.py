"""Reproducible 6-Strategy RAG Ablation Study over OfferPilot's real knowledge/ corpus.

Compares chunking (Fixed vs Heading-aware vs Contextual Retrieval),
retrieval & fusion (BM25 vs Dense vs Linear Min-Max vs RRF k=60),
and Corrective RAG (CRAG confidence gate + bilingual query expansion)
on Recall@5, MRR@5, NDCG@5, OOD False-Positive Rejection Rate, and P95 Latency.

Run from rag-service/:
    python scripts/ablation_study.py
"""
from __future__ import annotations

import asyncio
import hashlib
import math
import re
import sys
import tempfile
import time
from dataclasses import dataclass
from pathlib import Path

from continuous_rag.chunker import chunk_document, chunk_document_fixed
from continuous_rag.crag import CRAGRetriever
from continuous_rag.database import Database
from continuous_rag.embeddings import HashingEmbedder
from continuous_rag.models import ParsedDocument, ParsedSection, RetrievalHit, SourceCreate
from continuous_rag.retrieval import HybridRetriever


@dataclass(frozen=True)
class AblationCase:
    id: str
    category: str  # "in_domain" | "ambiguous" | "ood"
    query: str
    expected_source_substrings: tuple[str, ...]
    expected_keywords: tuple[str, ...] = ()


CASES: list[AblationCase] = [
    # --- Category A: In-Domain Technical Queries (12) ---
    AblationCase("in-01", "in_domain", "RAG 系统中如何设计文档分块策略以及 overlap 怎么选", ("chunking-strategy.md", "09-rag-retrieval"), ("分块",)),
    AblationCase("in-02", "in_domain", "RAG 检索效果如何评估 Recall@K MRR NDCG 指标区别", ("retrieval-evaluation.md", "09-rag-retrieval"), ("mrr",)),
    AblationCase("in-03", "in_domain", "LLM 流式输出前端 SSE 与 WebSocket 协议对比和心跳保活", ("streaming-sse.md",), ("sse",)),
    AblationCase("in-04", "in_domain", "ReAct 循环中 Thought Action Observation 范式如何防止死循环", ("react-loop.md", "01-architecture-design"), ("react",)),
    AblationCase("in-05", "in_domain", "Agent Harness 运行时边界控制与工程化设计", ("harness.md",), ("harness",)),
    AblationCase("in-06", "in_domain", "大模型 Function Calling 工具调用 JSON Schema 参数校验", ("tool-calling.md", "02-tool-management"), ("tool",)),
    AblationCase("in-07", "in_domain", "长对话 Context Window 上下文窗口压缩与管理策略", ("context-window.md", "04-memory-context"), ("context",)),
    AblationCase("in-08", "in_domain", "Multi-Agent 多智能体编排模式与任务协作", ("orchestration.md", "06-multi-agent-collab"), ("agent",)),
    AblationCase("in-09", "in_domain", "多智能体之间的上下文隔离 Context Isolation 如何防污染", ("context-isolation.md", "06-multi-agent-collab"), ("隔离",)),
    AblationCase("in-10", "in_domain", "LLM-as-a-Judge 自动评测的偏差与校准方法", ("llm-as-judge.md", "05-eval-and-vision"), ("judge",)),
    AblationCase("in-11", "in_domain", "Agent 工程中的错误处理重试降级与容错策略", ("error-handling.md", "03-fault-tolerance"), ("重试",)),
    AblationCase("in-12", "in_domain", "大模型采样参数 Temperature 与 Top-P 的作用与设置", ("temperature-sampling.md",), ("temperature",)),

    # --- Category B: Short / Cross-Lingual Ambiguous Queries (10) ---
    AblationCase("amb-01", "ambiguous", "chunk overlap", ("chunking-strategy.md", "09-rag-retrieval")),
    AblationCase("amb-02", "ambiguous", "流式断线重连", ("streaming-sse.md",)),
    AblationCase("amb-03", "ambiguous", "切片边界截断", ("chunking-strategy.md", "09-rag-retrieval")),
    AblationCase("amb-04", "ambiguous", "采样温度调优", ("temperature-sampling.md",)),
    AblationCase("amb-05", "ambiguous", "工具调用报错容错", ("error-handling.md", "03-fault-tolerance", "02-tool-management")),
    AblationCase("amb-06", "ambiguous", "评估指标排序", ("retrieval-evaluation.md", "09-rag-retrieval", "05-eval-and-vision")),
    AblationCase("amb-07", "ambiguous", "多代理上下文隔离", ("context-isolation.md", "06-multi-agent-collab")),
    AblationCase("amb-08", "ambiguous", "reasoning acting loop", ("react-loop.md", "01-architecture-design")),
    AblationCase("amb-09", "ambiguous", "prompt engineering few shot", ("prompt-engineering.md", "08-prompt-engineering")),
    AblationCase("amb-10", "ambiguous", "记忆窗口压缩", ("context-window.md", "04-memory-context")),

    # --- Category C: Out-of-Domain Noise Queries (8) ---
    AblationCase("ood-01", "ood", "西红柿炒鸡蛋先放盐还是先放糖比较好吃", ()),
    AblationCase("ood-02", "ood", "2026年世界杯决赛是在哪个城市体育场举行的", ()),
    AblationCase("ood-03", "ood", "南京夫子庙和玄武湖周末两日游交通攻略", ()),
    AblationCase("ood-04", "ood", "感冒发烧三十九度吃布洛芬还是对乙酰氨基酚", ()),
    AblationCase("ood-05", "ood", "钢琴入门指法练习哈农第一条怎么弹", ()),
    AblationCase("ood-06", "ood", "新手养多肉植物几天浇一次水合适", ()),
    AblationCase("ood-07", "ood", "吉他六线谱扫弦节奏型怎么看", ()),
    AblationCase("ood-08", "ood", "羽绒服可以用滚筒洗衣机烘干模式洗吗", ()),
]


def parse_markdown_document(path: Path, root: Path) -> ParsedDocument:
    rel = path.relative_to(root).as_posix()
    raw = path.read_text(encoding="utf-8")
    title = path.stem
    sections: list[ParsedSection] = []
    current_heading = title
    buffer: list[str] = []

    for line in raw.splitlines():
        if line.startswith("# ") and title == path.stem:
            title = line[2:].strip()
            current_heading = title
            continue
        heading_match = re.match(r"^#{2,3}\s+(.+)$", line)
        if heading_match:
            body = "\n".join(buffer).strip()
            if body:
                sections.append(ParsedSection(heading=current_heading, text=body))
            current_heading = heading_match.group(1).strip()
            buffer = []
        else:
            buffer.append(line)

    tail = "\n".join(buffer).strip()
    if tail:
        sections.append(ParsedSection(heading=current_heading, text=tail))
    if not sections:
        sections.append(ParsedSection(heading=title, text=raw.strip()))

    return ParsedDocument(title=title, canonical_url=f"https://knowledge.offerpilot.local/{rel}", text=raw.strip(), sections=sections)


def load_real_knowledge_docs(knowledge_root: Path) -> list[ParsedDocument]:
    docs: list[ParsedDocument] = []
    for path in sorted(knowledge_root.rglob("*.md")):
        rel = path.relative_to(knowledge_root).as_posix()
        if rel == "README.md" or rel.startswith("coaching-methodology/"):
            continue
        docs.append(parse_markdown_document(path, knowledge_root))
    return docs


async def build_db_for_chunker(
    tmp_dir: Path,
    name: str,
    docs: list[ParsedDocument],
    embedder: HashingEmbedder,
    chunk_mode: str,
) -> tuple[Database, int]:
    db = Database(tmp_dir / f"{name}.db")
    db.initialize()
    total_chunks = 0
    for idx, doc in enumerate(docs):
        source = db.create_source(SourceCreate(name=doc.title, url=doc.canonical_url, tags=["knowledge"]))
        if chunk_mode == "fixed":
            chunks = chunk_document_fixed(doc, chunk_size=500, overlap_chars=50)
        elif chunk_mode == "heading":
            chunks = chunk_document(doc, max_chars=900, overlap_chars=120, contextual_prefix=False)
        elif chunk_mode == "contextual":
            chunks = chunk_document(doc, max_chars=900, overlap_chars=120, contextual_prefix=True)
        else:
            raise ValueError(chunk_mode)
        vectors = await embedder.embed_documents([f"{c.heading}\n{c.text}" for c in chunks])
        job = db.create_sync_job(source.id)
        db.activate_document(
            job_id=job.id,
            source_id=source.id,
            title=doc.title,
            canonical_url=doc.canonical_url,
            content_hash=hashlib.sha256(f"{name}-{idx}".encode()).hexdigest(),
            etag=None,
            last_modified=None,
            chunks=chunks,
            embeddings=vectors,
            embedding_model=embedder.model,
        )
        total_chunks += len(chunks)
    return db, total_chunks


def is_hit_relevant(hit: RetrievalHit, case: AblationCase) -> bool:
    url_l = hit.source_url.casefold()
    source_ok = any(sub.casefold() in url_l for sub in case.expected_source_substrings)
    if not source_ok:
        return False
    if not case.expected_keywords:
        return True
    haystack = f"{hit.title}\n{hit.heading}\n{hit.text}".casefold()
    return all(kw.casefold() in haystack for kw in case.expected_keywords)


def percentile(values: list[float], p: float) -> float:
    if not values:
        return 0.0
    ordered = sorted(values)
    idx = min(len(ordered) - 1, max(0, int(round((p / 100.0) * (len(ordered) - 1)))))
    return ordered[idx]


async def evaluate_strategy(
    label: str,
    search_fn,
    *,
    top_k: int = 5,
) -> dict[str, float | str | int]:
    in_domain_cases = [c for c in CASES if c.category != "ood"]
    ood_cases = [c for c in CASES if c.category == "ood"]

    # Warm up cache once before timing
    await search_fn(in_domain_cases[0].query)

    hits_count = 0
    mrr_sum = 0.0
    ndcg_sum = 0.0
    latencies_ms: list[float] = []

    for case in in_domain_cases:
        t0 = time.perf_counter()
        hits = await search_fn(case.query)
        latencies_ms.append((time.perf_counter() - t0) * 1000.0)

        rel_ranks = [idx for idx, h in enumerate(hits, start=1) if is_hit_relevant(h, case)]
        if rel_ranks:
            hits_count += 1
            mrr_sum += 1.0 / rel_ranks[0]
            dcg = sum(1.0 / math.log2(r + 1) for r in rel_ranks)
            ideal = sum(1.0 / math.log2(r + 1) for r in range(1, min(len(rel_ranks), top_k) + 1))
            ndcg_sum += dcg / ideal if ideal else 0.0

    ood_rejected = 0
    for case in ood_cases:
        t0 = time.perf_counter()
        hits = await search_fn(case.query)
        latencies_ms.append((time.perf_counter() - t0) * 1000.0)
        if len(hits) == 0:
            ood_rejected += 1

    n_in = len(in_domain_cases)
    n_ood = len(ood_cases)
    return {
        "strategy": label,
        "recall": hits_count / n_in,
        "mrr": mrr_sum / n_in,
        "ndcg": ndcg_sum / n_in,
        "ood_reject": ood_rejected / n_ood,
        "p95_ms": percentile(latencies_ms, 95),
    }


async def main() -> None:
    repo_root = Path(__file__).resolve().parents[2]
    knowledge_root = repo_root / "knowledge"
    docs = load_real_knowledge_docs(knowledge_root)
    embedder = HashingEmbedder(dimensions=256)

    with tempfile.TemporaryDirectory(prefix="offerpilot-ablation-") as tmp:
        tmp_path = Path(tmp)
        db_fixed, n_fixed = await build_db_for_chunker(tmp_path, "fixed", docs, embedder, "fixed")
        db_heading, n_heading = await build_db_for_chunker(tmp_path, "heading", docs, embedder, "heading")
        db_ctx, n_ctx = await build_db_for_chunker(tmp_path, "contextual", docs, embedder, "contextual")

        print(f"Real Knowledge Docs: {len(docs)} Markdown files from knowledge/")
        print(f"Chunk counts -> Fixed-500: {n_fixed} | Heading(900/120): {n_heading} | Contextual(900/120): {n_ctx}")
        print(f"Benchmark Queries: {len(CASES)} total (12 in-domain + 10 short/cross-lingual + 8 OOD noise)\n")

        r_fixed = HybridRetriever(db_fixed, embedder, enable_cache=True)
        r_heading = HybridRetriever(db_heading, embedder, enable_cache=True)
        r_ctx = HybridRetriever(db_ctx, embedder, enable_cache=True)
        crag = CRAGRetriever(r_ctx, correct_threshold=0.45, reject_threshold=0.32)

        if "--verbose" in sys.argv:
            print("--- CRAG per-query confidence diagnostics ---")
            for c in CASES:
                res = await crag.search(c.query, top_k=5)
                rel = any(is_hit_relevant(h, c) for h in res.hits) if c.category != "ood" else (len(res.hits) == 0)
                print(f"{c.id:<6} [{c.category:<9}] verdict={res.verdict:<9} action={res.action:<8} conf={res.confidence:.3f} ok={rel}")
            print()

        strategies = [
            ("S1: Fixed-500 + BM25", lambda q: r_fixed.search(q, top_k=5, mode="bm25")),
            ("S2: Heading + Dense", lambda q: r_heading.search(q, top_k=5, mode="dense")),
            ("S3: Heading + Linear(0.5/0.5)", lambda q: r_heading.search(q, top_k=5, mode="hybrid", fusion="linear")),
            ("S4: Heading + Hybrid RRF(k=60)", lambda q: r_heading.search(q, top_k=5, mode="hybrid", fusion="rrf")),
            ("S5: Contextual + Hybrid RRF", lambda q: r_ctx.search(q, top_k=5, mode="hybrid", fusion="rrf")),
            ("S6: Contextual + RRF + CRAG Gate", lambda q: _crag_hits(crag, q)),
        ]

        print(f"{'Strategy':<35} | {'Recall@5':>8} | {'MRR@5':>7} | {'NDCG@5':>7} | {'OOD Reject':>10} | {'P95 (ms)':>8}")
        print("-" * 92)
        for label, fn in strategies:
            row = await evaluate_strategy(label, fn, top_k=5)
            print(
                f"{row['strategy']:<35} | {row['recall']*100:7.1f}% | {row['mrr']:7.3f} | "
                f"{row['ndcg']:7.3f} | {row['ood_reject']*100:9.1f}% | {row['p95_ms']:8.2f}"
            )


async def _crag_hits(crag: CRAGRetriever, query: str) -> list[RetrievalHit]:
    res = await crag.search(query, top_k=5)
    return res.hits


if __name__ == "__main__":
    asyncio.run(main())
