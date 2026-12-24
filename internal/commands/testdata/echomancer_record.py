"""Record how the real ECHOMANCER answers the requests in echomancer_recorded.json.

It made echomancer_recorded.json on 2026-12-24 from a checkout of
github.com/bromigos-org/echomancer at commit 0a7f801. It runs the service's
real app and routes; only the graph database under them is the in-memory
client the service's own tests use (tests/test_scope_purge.py). To record
again, from that checkout after `uv sync`:

    ECHOMANCER_CONFIG_FILE= ECHOMANCER_TENANT_ID=bromigos \
    ECHOMANCER_LLM=openai/gpt-4o-mini ECHOMANCER_EMBEDDING=text-embedding-3-small \
    ECHOMANCER_EMBEDDING_DIMENSIONS=1536 \
    uv run python -I <this file> cases.json > answers.json

cases.json is a list of the recording's cases without status and detail.
The bearer tokens are the inert defaults tests/test_scope_purge.py sets.
"""

import json
import sys
from os import environ

sys.path.insert(0, "tests")
import test_scope_purge as t  # noqa: E402  (sets the inert tokens)
from echomancer.main import create_app  # noqa: E402
from echomancer.settings import Settings  # noqa: E402
from fastapi.testclient import TestClient  # noqa: E402

cases = json.load(open(sys.argv[1]))
tokens = {
    "service": environ["ECHOMANCER_TOKEN"],
    "admin": environ["ECHOMANCER_ADMIN_OPERATOR_TOKEN"],
    "read_operator": environ["ECHOMANCER_READ_OPERATOR_TOKEN"],
    "none": None,
}


def client(enabled: bool) -> TestClient:
    return TestClient(
        create_app(
            settings_factory=lambda: Settings(
                echomancer_tenant_id="bromigos",
                echomancer_scope_purge_enabled=enabled,
            ),
            backend=t._backend(t.FakeClient(), enabled=enabled),
        )
    )


clients = {True: client(True), False: client(False)}
out = []
for case in cases:
    headers = {"Content-Type": "application/json"}
    if tokens[case["token"]] is not None:
        headers["Authorization"] = "Bearer " + tokens[case["token"]]
    answer = clients[case["purge_enabled"]].post(case["path"], content=case["body"], headers=headers)
    detail = None
    if answer.headers.get("content-type", "").startswith("application/json"):
        detail = answer.json().get("detail")
    if isinstance(detail, list):
        detail = [error.get("type") for error in detail]
    out.append({**case, "status": answer.status_code, "detail": detail})
json.dump(out, sys.stdout, indent=2)
