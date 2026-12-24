from __future__ import annotations

import argparse
import asyncio
import json
import sys
from pathlib import Path

from pydantic import TypeAdapter

from .collection import CollectionSynchronizer
from .evaluation import evaluate_retrieval, validate_eval_corpus
from .factory import build_service
from .knowledge_evaluation import evaluate_knowledge_governance
from .models import CollectionManifest, SourceCreate


def build_parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(prog="continuous-rag")
    subparsers = parser.add_subparsers(dest="command", required=True)
    subparsers.add_parser("init", help="initialize the SQLite database")
    add = subparsers.add_parser("add-source", help="register a web source")
    add.add_argument("--name", required=True)
    add.add_argument("--url", required=True)
    sync = subparsers.add_parser("sync", help="synchronize a source now")
    sync.add_argument("source_id")
    sync.add_argument("--force", action="store_true", help="ignore HTTP cache validators and reparse")
    search = subparsers.add_parser("search", help="run hybrid retrieval")
    search.add_argument("query")
    search.add_argument("--top-k", type=int, default=5)
    search.add_argument("--mode", choices=["bm25", "dense", "hybrid"], default="hybrid")
    ask = subparsers.add_parser("ask", help="answer with citations")
    ask.add_argument("query")
    ask.add_argument("--top-k", type=int, default=5)
    ask.add_argument("--llm", action="store_true")
    ask.add_argument("--mode", choices=["bm25", "dense", "hybrid"], default="hybrid")
    evaluate = subparsers.add_parser("eval", help="evaluate retrieval")
    evaluate.add_argument("--corpus", type=Path, required=True)
    evaluate.add_argument("--top-k", type=int, default=5)
    evaluate.add_argument("--source-id", action="append", default=[])
    evaluate.add_argument("--mode", choices=["bm25", "dense", "hybrid"], default="hybrid")
    evaluate.add_argument(
        "--allow-draft", action="store_true", help="include non-human-reviewed cases"
    )
    eval_validate = subparsers.add_parser(
        "eval-validate", help="validate IDs and relevance labels against the current index"
    )
    eval_validate.add_argument("--corpus", type=Path, required=True)
    collection_sync = subparsers.add_parser(
        "collection-sync", help="synchronize a version-controlled multi-page collection"
    )
    collection_sync.add_argument("--manifest", type=Path, required=True)
    collection_sync.add_argument(
        "--force", action="store_true", help="ignore HTTP cache validators and reparse every page"
    )
    knowledge_rebuild = subparsers.add_parser(
        "knowledge-rebuild", help="rebuild normalized candidates, mentions, evidence, and heat"
    )
    knowledge_rebuild.add_argument("--force", action="store_true")
    subparsers.add_parser("knowledge-stats", help="show knowledge governance registry statistics")
    knowledge_eval = subparsers.add_parser(
        "knowledge-eval", help="run the human-reviewed classification and dedup corpus"
    )
    knowledge_eval.add_argument("--corpus", type=Path, required=True)
    return parser


async def run(args: argparse.Namespace) -> int:
    service = build_service()
    service.database.initialize()
    if args.command == "init":
        print(json.dumps({"database": str(service.database.path), "status": "initialized"}, ensure_ascii=False))
    elif args.command == "add-source":
        source = service.create_source(SourceCreate(name=args.name, url=args.url))
        print(source.model_dump_json(indent=2))
    elif args.command == "sync":
        if args.force:
            service.database.clear_source_cache_headers(args.source_id)
        job = await service.sync_now(args.source_id)
        print(job.model_dump_json(indent=2))
        return 0 if job.status in {"succeeded", "unchanged"} else 1
    elif args.command == "search":
        hits = await service.retrieve(args.query, top_k=args.top_k, mode=args.mode)
        print(json.dumps([hit.model_dump() for hit in hits], ensure_ascii=False, indent=2))
    elif args.command == "ask":
        answer = await service.answer(
            args.query, top_k=args.top_k, use_llm=args.llm, mode=args.mode
        )
        print(answer.model_dump_json(indent=2))
    elif args.command == "eval":
        report = await evaluate_retrieval(
            service.retriever,
            args.corpus,
            top_k=args.top_k,
            source_ids=args.source_id,
            mode=args.mode,
            allow_draft=args.allow_draft,
        )
        print(report.model_dump_json(indent=2))
    elif args.command == "collection-sync":
        manifest = TypeAdapter(CollectionManifest).validate_json(
            args.manifest.read_text(encoding="utf-8")
        )
        report = await CollectionSynchronizer(service).sync(
            manifest, force_refresh=args.force
        )
        print(report.model_dump_json(indent=2))
        return 0 if report.failed == 0 else 1
    elif args.command == "eval-validate":
        report = validate_eval_corpus(service.database, args.corpus)
        print(json.dumps(report, ensure_ascii=False, indent=2))
        return 0 if not report["duplicate_ids"] and not report["missing_label_cases"] else 1
    elif args.command == "knowledge-rebuild":
        reports = await service.rebuild_knowledge_registry(force=args.force)
        print(json.dumps({
            "sources": [
                {
                    "source_id": report.source_id,
                    "document_id": report.document_id,
                    "candidate_count": report.candidate_count,
                    "created_count": report.created_count,
                    "merged_count": report.merged_count,
                    "mention_count": report.mention_count,
                    "evidence_count": report.evidence_count,
                    "published_count": report.published_count,
                }
                for report in reports
            ],
            "stats": service.registry.stats(),
        }, ensure_ascii=False, indent=2))
    elif args.command == "knowledge-stats":
        print(json.dumps(service.registry.stats(), ensure_ascii=False, indent=2))
    elif args.command == "knowledge-eval":
        report = evaluate_knowledge_governance(args.corpus)
        print(json.dumps(report, ensure_ascii=False, indent=2))
        return 0 if report["passed"] else 1
    return 0


def main() -> None:
    if hasattr(sys.stdout, "reconfigure"):
        sys.stdout.reconfigure(encoding="utf-8")
    raise SystemExit(asyncio.run(run(build_parser().parse_args())))


if __name__ == "__main__":
    main()

