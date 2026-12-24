from fastapi.testclient import TestClient

from continuous_rag.api import app


def test_w3c_traceparent_propagated_on_response():
    client = TestClient(app)
    incoming_trace_id = "4bf92f3577b34da6a3ce929d0e0e4736"
    incoming_parent = "00f067aa0ba902b7"
    resp = client.get(
        "/health/live",
        headers={"traceparent": f"00-{incoming_trace_id}-{incoming_parent}-01"},
    )
    assert resp.status_code == 200
    assert resp.headers["X-Trace-ID"] == incoming_trace_id
    out = resp.headers["traceparent"].split("-")
    assert len(out) == 4
    assert out[0] == "00"
    assert out[1] == incoming_trace_id
    assert out[2] != incoming_parent
    assert len(out[2]) == 16


def test_invalid_traceparent_generates_fresh_trace():
    client = TestClient(app)
    resp = client.get("/health/live", headers={"traceparent": "invalid-header"})
    assert resp.status_code == 200
    assert len(resp.headers["X-Trace-ID"]) == 32
    assert resp.headers["traceparent"].startswith(f"00-{resp.headers['X-Trace-ID']}-")
