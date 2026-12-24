from pathlib import Path

from pydantic import TypeAdapter

from continuous_rag.models import EvalCase


def test_agent_interview_draft_has_expected_distribution() -> None:
    path = Path("evals/agent-interview-retrieval-draft-v0.1.json")
    cases = TypeAdapter(list[EvalCase]).validate_json(path.read_text(encoding="utf-8"))

    assert len(cases) == 100
    assert len({case.id for case in cases}) == 100
    assert len({case.query for case in cases}) == 100
    assert sum(case.category == "exact" for case in cases) == 70
    assert sum(case.category == "paraphrase" for case in cases) == 20
    assert sum(case.category == "cross_source" for case in cases) == 10
    assert all(case.review_status == "draft" for case in cases)

