import json
import re
from pathlib import Path
from typing import Any

import pytest
import yaml

from observebase_bench import adapter, api, model_call, server
from observebase_bench.loop_options import LoopOptions

REPO = Path(__file__).resolve().parents[2]
API = REPO / "api"


def read_yaml(path: Path) -> dict[str, Any]:
    return yaml.load(path.read_text(encoding="utf-8"), Loader=getattr(yaml, "CSafeLoader", yaml.SafeLoader))


OPENAPI = read_yaml(API / "openapi.yaml")
FLOORS = [line.split("\t") for line in (REPO / "internal/app/testdata/route-floors.tsv").read_text().splitlines()]


def resolve(schema: dict[str, Any]) -> dict[str, Any]:
    while "$ref" in schema:
        schema = OPENAPI["components"]["schemas"][schema["$ref"].rsplit("/", 1)[-1]]
    if len(schema.get("allOf", ())) == 1:
        return resolve(schema["allOf"][0])
    return schema


def field(schema: dict[str, Any], path: str) -> dict[str, Any]:
    for name in path.split("."):
        schema = resolve(schema)
        if name == "[]":
            schema = schema["items"]
        else:
            schema = next(found["properties"][name] for found in map(resolve, schema.get("oneOf", [schema])) if name in found["properties"])
    return resolve(schema)


def operation(method: str, path: str) -> dict[str, Any]:
    file, _, name = OPENAPI["paths"][path]["$ref"].partition("#/")
    return read_yaml(API / file)[name][method.lower()]


def json_schema(content: dict[str, Any]) -> dict[str, Any]:
    return resolve(content["content"]["application/json"]["schema"])


ANSWER = "request.finding"
CALLS = [
    ("POST", "/observations", {"title"}, "201", ("observation.id",)),
    ("POST", "/runs", {"kind", "prompt", "as_of", "observation_id", "dashboard_id"}, "202", ("request.id",)),
    (
        "GET",
        "/runs/{id}",
        set(),
        "200",
        (
            *(f"request.{name}" for name in ("id", "state", "error", "failure_code", "as_of", "created_at", "finished_at", "dashboard_id", "base_version", "result_version", "proposal_id")),
            *(f"request.steps.[].{name}" for name in ("at", "attempt", "phase", "tool", "status", "message", "duration_ms")),
            *(f"request.usage.{name}" for name in ("input_tokens", "output_tokens", "cache_read_tokens", "cache_write_tokens", "cost_usd", "model_calls", "tool_calls", "call_limit", "stage_at_save")),
            *(f"{ANSWER}.{name}" for name in ("markdown", "onset", "impact", "confidence", "ruled_out", "next_steps", "no_incident", "ask_on.dashboard_id")),
            *(f"{ANSWER}.root_cause.{name}" for name in ("component", "kind", "summary")),
            *(f"{ANSWER}.causes.[].{name}" for name in ("component.kind", "component.name", "component.namespace", "kind", "mechanism", "trigger.kind", "trigger.key", "trigger.value", "onset", "affected.[].name", "relation", "knock_on_of", "evidence.queries", "evidence.trace_ids", "band", "stated")),
        ),
    ),
    ("POST", "/runs/{id}/cancel", set(), None, ()),
    ("POST", "/imports", {"json"}, "201", ("dashboard.id", "version.version")),
    ("GET", "/mcp-sources/{uid}/tools", set(), "200", ("tools.[].name", "tools.[].state", "tools.[].refusal", "tools.[].read_only")),
    ("GET", "/dashboards/{id}/versions/{version}", set(), "200", ("version.spec",)),
    ("GET", "/proposals/{id}", set(), "200", ("spec",)),
]


@pytest.mark.parametrize(("method", "path", "sent", "status", "read"), CALLS, ids=[f"{call[0]} {call[1]}" for call in CALLS])
def test_the_api_has_every_route_and_field_the_adapters_use(method, path, sent, status, read):
    described = operation(method, path)
    if sent:
        assert sent <= set(json_schema(described["requestBody"])["properties"])
    for name in read:
        assert field(json_schema(described["responses"][status]), name)


@pytest.mark.parametrize(("method", "path"), [call[:2] for call in CALLS])
def test_a_service_account_key_reaches_every_route_the_adapters_use(method, path):
    assert [row[3] for row in FLOORS if row[:2] == [method, f"/api/v1{path}"]] in (["read"], ["write"])


def test_the_adapters_start_and_wait_for_runs_with_the_kinds_and_states_the_api_names():
    kinds = field(json_schema(operation("POST", "/runs")["requestBody"]), "kind")["enum"]
    assert {"ask", "investigate", "revise"} <= set(kinds)
    assert set(api.TERMINAL_STATES) <= set(OPENAPI["components"]["schemas"]["RunState"]["enum"])


def test_the_server_has_every_setting_the_adapters_send():
    documented = {name for name in re.findall(r'"name": "(OBSERVEBASE_\w+)"', (REPO / "reference/settings.json").read_text())}
    config = server.ServerConfig(
        "img", "net", "replay", llm_model="m", llm_effort="high", run_max_cost_usd=1, replay_dir=Path("fixtures"),
        **{**LoopOptions().server_settings(), "investigation_calls": 20, "code_mode": True},
        extra_env=adapter.mcp_source_settings("host"),
    )
    assert set(server.server_env(config, "postgres://db")) <= documented


def test_the_replay_fixtures_call_tools_the_server_has():
    tools = {tool["name"] for tool in json.loads((REPO / "reference/tools.json").read_text())["tools"]}
    for fixture in (REPO / "benchmarks/fixtures").glob("*.json"):
        for turn in json.loads(fixture.read_text())["turns"]:
            assert {call["name"] for call in turn["tool_calls"]} <= tools, fixture.name


def test_the_price_table_the_dashboard_write_reads_is_where_it_looks():
    assert model_call.price_for("claude-haiku-5-5", model_call.load_prices())["input"] > 0
