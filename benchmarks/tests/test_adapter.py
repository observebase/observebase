import io
import json
import stat
import urllib.error
import urllib.request
from pathlib import Path
from typing import Any

import pytest

from observebase_bench import adapter, api, atif, replay
from observebase_bench.ledger import SpendCapReached, SpendLedger
from observebase_bench.loop_options import LoopOptions


def test_the_ledger_sums_every_recorded_trial_and_refuses_room_at_the_cap(tmp_path: Path):
    ledger = SpendLedger(tmp_path / "jobs" / "spend.jsonl", cap_usd=1.0)
    ledger.ensure_room()
    assert ledger.record("trial-1", 0.4) == pytest.approx(0.4)
    assert ledger.record("trial-2", 0.6) == pytest.approx(1.0)
    assert ledger.total() == pytest.approx(1.0)
    assert [json.loads(line)["trial"] for line in ledger.path.read_text().splitlines()] == ["trial-1", "trial-2"]
    with pytest.raises(SpendCapReached, match=r"cap of \$1\.00 is reached \(\$1\.0000 spent\)") as caught:
        ledger.ensure_room()
    assert (caught.value.spent_usd, caught.value.cap_usd) == (pytest.approx(1.0), 1.0)


@pytest.mark.parametrize(
    ("given", "sent", "recorded"),
    [
        (
            {},
            {"investigation_calls": None, "investigation_loop": True, "investigation_calls_max": 40, "finding_grounding": "enforce", "investigation_brief": "on", "code_mode": None},
            {"investigation_calls": "server default", "code_mode": "server default"},
        ),
        (
            {"investigation_calls": 50, "investigation_loop": False, "finding_grounding": "off", "investigation_brief": "off", "code_mode": False},
            {"investigation_calls": 50, "investigation_loop": False, "investigation_calls_max": 50, "finding_grounding": "off", "investigation_brief": "off", "code_mode": False},
            {"investigation_calls": 50, "code_mode": False},
        ),
        (
            {"investigation_calls": 20, "investigation_calls_max": 30, "code_mode": True},
            {"investigation_calls": 20, "investigation_loop": True, "investigation_calls_max": 30, "finding_grounding": "enforce", "investigation_brief": "on", "code_mode": True},
            {"investigation_calls": 20, "code_mode": True},
        ),
    ],
)
def test_loop_options_always_send_the_loop_settings_and_record_what_was_not_sent(given, sent, recorded):
    options = LoopOptions(**given)
    assert options.server_settings() == sent
    assert options.recorded_loop_settings() == {**sent, **recorded}


@pytest.mark.parametrize(
    ("given", "message"),
    [
        ({"investigation_calls": 30, "investigation_calls_max": 20}, r"below the investigation calls \(30\)"),
        ({"investigation_calls_max": 5}, "greater than or equal to 6"),
        ({"investigation_calls": 5}, "greater than or equal to 6"),
        ({"finding_grounding": "report"}, "finding_grounding"),
    ],
)
def test_loop_options_refuse_a_ceiling_below_the_calls_or_values_out_of_range(given, message):
    with pytest.raises(ValueError, match=message):
        LoopOptions(**given)


def test_a_ceiling_without_a_call_limit_may_be_as_low_as_the_server_takes():
    assert LoopOptions(investigation_calls_max=6).server_settings()["investigation_calls_max"] == 6


def test_loop_option_notes_say_what_was_sent_and_where_it_came_from():
    defaults, given = LoopOptions(), LoopOptions(investigation_calls=16, finding_grounding="off", code_mode=True)
    assert defaults.grounding_note().startswith("finding grounding: enforce (the adapter's default)")
    assert given.grounding_note().startswith("finding grounding: off (as given)")
    assert defaults.code_mode_note() == "code mode: server default, not sent, so the agent has no run_code"
    assert given.code_mode_note().startswith("code mode: true (as given)")
    assert defaults.loop_note().startswith(
        "investigation loop: true, calls max 40, calls server default, by task type, preflight sweep: on"
    )
    assert given.loop_note().startswith("investigation loop: true, calls max 40, calls 16, preflight sweep: on")


def test_run_options_take_the_spend_cap_and_its_ledger_together(tmp_path: Path):
    assert adapter.RunOptions().spend_ledger() is None
    ledger = adapter.RunOptions(spend_cap_usd=2, ledger_path=str(tmp_path / "spend.jsonl")).spend_ledger()
    assert (ledger.path, ledger.cap_usd) == (tmp_path / "spend.jsonl", 2)
    for half in ({"spend_cap_usd": 2}, {"ledger_path": "spend.jsonl"}):
        with pytest.raises(ValueError, match="go together"):
            adapter.RunOptions(**half)


@pytest.mark.parametrize(
    ("model", "expected"),
    [
        ("anthropic/claude-sonnet-5-5", ("anthropic", "claude-sonnet-5-5")),
        ("openai/org/model", ("openai", "org/model")),
        ("replay/replay", ("replay", None)),
    ],
)
def test_a_model_name_splits_into_provider_and_model(model, expected):
    assert adapter.split_model(model) == expected


@pytest.mark.parametrize("model", [None, "", "claude-sonnet-5-5"])
def test_a_model_name_without_a_provider_is_refused_with_the_flag_to_use(model):
    with pytest.raises(ValueError, match="--model anthropic/"):
        adapter.split_model(model, "--model")


def test_the_model_key_is_read_from_its_file_and_never_needed_for_replay(tmp_path: Path):
    key_file = tmp_path / "anthropic.key"
    key_file.write_text("  secret-key\n")
    assert adapter.llm_key("anthropic", str(key_file)) == "secret-key"
    assert adapter.llm_key("replay", None) is None
    with pytest.raises(ValueError, match="set OBSERVEBASE_BENCH_LLM_KEY_FILE with --ae to the path"):
        adapter.llm_key("anthropic", None, " with --ae")


def test_spend_is_recorded_only_with_a_ledger_and_a_request(tmp_path: Path, finished_request):
    ledger = SpendLedger(tmp_path / "spend.jsonl", 10)
    adapter.record_spend(None, "trial", finished_request)
    adapter.record_spend(ledger, "trial", None)
    assert not ledger.path.exists()
    adapter.record_spend(ledger, "trial", finished_request)
    adapter.record_spend(ledger, "unpriced", {"usage": {"cost_usd": None}})
    assert [json.loads(line)["cost_usd"] for line in ledger.path.read_text().splitlines()] == [0.0123, 0.0]


class FakeRuns:
    def __init__(self, states: list[str], cancel_error: bool = False):
        self.states = states
        self.cancel_error = cancel_error
        self.started: list[dict[str, Any]] = []
        self.canceled: list[str] = []

    def start_run(self, body: dict[str, Any]) -> str:
        self.started.append(body)
        return "run-1"

    def get_run(self, run_id: str) -> dict[str, Any]:
        state = self.states.pop(0) if len(self.states) > 1 else self.states[0]
        return {"id": run_id, "state": state}

    def cancel_run(self, run_id: str) -> None:
        self.canceled.append(run_id)
        if self.cancel_error:
            raise api.ApiError(409, "already finished")


def test_a_run_that_finishes_in_time_is_returned_and_recorded():
    runs, recorded = FakeRuns(["succeeded"]), []
    request, timeout = adapter.run_to_end(runs, {"kind": "ask"}, 60, recorded.append)
    assert (request["state"], timeout, runs.canceled) == ("succeeded", None, [])
    assert recorded == [request]
    assert runs.started == [{"kind": "ask"}]


@pytest.mark.parametrize(
    ("states", "cancel_error", "final"),
    [(["running", "canceled"], False, "canceled"), (["running"], True, "running")],
)
def test_a_run_past_its_budget_is_canceled_and_returned_with_the_timeout(states, cancel_error, final):
    runs, recorded = FakeRuns(states, cancel_error), []
    request, timeout = adapter.run_to_end(runs, {}, -5, recorded.append, grace_sec=0)
    assert request["state"] == final
    assert isinstance(timeout, api.RunTimeout)
    assert runs.canceled == ["run-1"]
    assert recorded == [request]


def test_waiting_for_a_run_polls_until_a_terminal_state_or_the_deadline():
    now, slept = [0.0], []

    def sleep(seconds: float) -> None:
        slept.append(seconds)
        now[0] += seconds

    states = iter(["queued", "running", "failed"])
    request = api.wait_for_terminal(lambda: {"state": next(states)}, 10, 2, clock=lambda: now[0], sleep=sleep)
    assert (request["state"], slept) == ("failed", [2, 2])
    with pytest.raises(api.RunTimeout, match="still running after 3 seconds"):
        api.wait_for_terminal(lambda: {"state": "running"}, 3, 2, clock=lambda: now[0], sleep=sleep)


class FakeResponse(io.BytesIO):
    def __enter__(self):
        return self

    def __exit__(self, *exc):
        return False


@pytest.fixture
def http(monkeypatch):
    sent: list[urllib.request.Request] = []
    replies: list[Any] = []

    def urlopen(request, timeout):
        sent.append(request)
        reply = replies.pop(0)
        if isinstance(reply, Exception):
            raise reply
        return FakeResponse(json.dumps(reply).encode() if reply is not None else b"")

    monkeypatch.setattr(urllib.request, "urlopen", urlopen)
    return sent, replies


@pytest.mark.parametrize(
    ("call", "reply", "method", "path", "body", "result"),
    [
        (lambda c: c.create_observation("t"), {"observation": {"id": "o1"}}, "POST", "/observations", {"title": "t"}, "o1"),
        (lambda c: c.start_run({"kind": "ask"}), {"request": {"id": "r1"}}, "POST", "/runs", {"kind": "ask"}, "r1"),
        (lambda c: c.get_run("r1"), {"request": {"state": "running"}}, "GET", "/runs/r1", None, {"state": "running"}),
        (lambda c: c.cancel_run("r1"), None, "POST", "/runs/r1/cancel", {}, None),
        (lambda c: c.import_grafana({"uid": "u"}), {"version": 1}, "POST", "/imports", {"json": '{"uid": "u"}'}, {"version": 1}),
        (lambda c: c.mcp_tools("code"), {"tools": [{"name": "grep"}]}, "GET", "/mcp-sources/code/tools", None, [{"name": "grep"}]),
        (lambda c: c.proposal("p1"), {"spec": {}}, "GET", "/proposals/p1", None, {"spec": {}}),
        (lambda c: c.dashboard_version("d1", 3), {"version": {"spec": {}}}, "GET", "/dashboards/d1/versions/3", None, {"spec": {}}),
    ],
)
def test_the_api_client_calls_the_v1_api_with_the_service_account_key(http, call, reply, method, path, body, result):
    sent, replies = http
    replies.append(reply)
    assert call(api.Client("http://127.0.0.1:9", "obk_key")) == result
    request = sent[0]
    assert (request.get_method(), request.full_url) == (method, f"http://127.0.0.1:9/api/v1{path}")
    assert request.get_header("Authorization") == "Bearer obk_key"
    assert (json.loads(request.data) if request.data else None) == body


def test_an_api_error_carries_the_status_and_the_body(http):
    sent, replies = http
    replies.append(urllib.error.HTTPError("http://x", 404, "Not Found", {}, io.BytesIO(b"no such run")))
    with pytest.raises(api.ApiError, match="HTTP 404: no such run") as caught:
        api.Client("http://x", "k").get_run("missing")
    assert caught.value.status == 404


def test_the_mcp_sources_file_approves_only_the_named_tools():
    assert adapter.mcp_sources_yaml("code", "Code", "Read code.", "http://code:8080/mcp", ["read_file", "grep"]) == (
        "mcpSources:\n"
        "  - uid: code\n"
        "    name: Code\n"
        "    description: Read code.\n"
        '    url: "http://code:8080/mcp"\n'
        "    audience: everyone\n"
        "    allowPrivate: true\n"
        '    approve: ["read_file", "grep"]\n'
    )
    assert adapter.mcp_source_settings("code.internal") == (
        ("OBSERVEBASE_MCP_SOURCES_FILE", "/etc/observebase/mcp-sources.yaml"),
        ("OBSERVEBASE_OUTBOUND_DOMAINS", "code.internal"),
    )


@pytest.mark.parametrize(
    ("entry", "parent"),
    [
        ({"knock_on_of": 0}, 0),
        ({"knock_on_of": 2, "relation": "knock_on"}, 2),
        ({"knock_on_of": 0, "relation": "independent"}, None),
        ({"knock_on_of": True}, None),
        ({"knock_on_of": "0"}, None),
        ({}, None),
    ],
)
def test_a_cause_is_a_knock_on_only_of_an_integer_index(entry, parent):
    assert adapter.knock_on_of(entry) == parent


def test_causes_split_into_stated_roots_their_knock_ons_and_the_unconfirmed():
    entries = [
        {"name": "root"},
        {"name": "follows root", "knock_on_of": 0},
        {"name": "guess", "stated": False},
        {"name": "follows guess", "knock_on_of": 2},
        "not a cause",
        {"name": "second root", "relation": "independent", "knock_on_of": 0},
    ]
    found = adapter.read_causes(entries)
    assert [(index, entry["name"]) for index, entry in found.roots] == [(0, "root"), (5, "second root")]
    assert [(index, entry["name"], parent) for index, entry, parent in found.knock_ons] == [(1, "follows root", 0)]
    assert [(index, entry["name"]) for index, entry in found.unconfirmed] == [(2, "guess"), (3, "follows guess")]


def test_usage_reads_a_request_and_adds_another_usage():
    empty = atif.Usage.from_request({})
    assert empty == atif.Usage()
    assert empty.plus(atif.Usage()).cost_usd is None
    usage = atif.Usage.from_request({"usage": {"input_tokens": 10, "cache_read_tokens": 5, "cache_write_tokens": 1, "cost_usd": 0.5}})
    total = usage.plus(atif.Usage(input_tokens=2, output_tokens=3, model_calls=1))
    assert (total.input_tokens, total.output_tokens, total.cost_usd, total.model_calls, total.prompt_tokens) == (12, 3, 0.5, 1, 18)


@pytest.mark.parametrize(
    ("cause", "line"),
    [
        (
            {"component": {"name": "cart", "namespace": "shop"}, "kind": "deployment", "mechanism": "OOM", "band": "high", "trigger": {"key": "memory", "value": "64Mi"}},
            "Cause 1 (high confidence, stated): shop/cart (deployment) - OOM Trigger: memory=64Mi",
        ),
        (
            {"component": {"name": "db"}, "kind": "service", "mechanism": "slow", "relation": "knock_on", "knock_on_of": 0, "stated": False, "trigger": {"key": "flag"}},
            "Cause 1 (unconfirmed): knock-on of cause 1, db (service) - slow Trigger: flag",
        ),
        ({"component": "checkout", "kind": "other", "mechanism": "errors", "trigger": "deploy"}, "Cause 1 (stated): checkout (other) - errors"),
    ],
)
def test_a_cause_line_names_band_state_relation_component_and_trigger(cause, line):
    assert atif.cause_line(1, cause) == line


@pytest.mark.parametrize(
    ("request_", "saved", "text"),
    [
        ({"finding": {"markdown": "Plain."}}, None, "Plain."),
        ({"finding": {"markdown": "Body."}}, "Saved text.", "Saved text."),
        (
            {
                "finding": {
                    "markdown": "Body.",
                    "causes": [{"component": "a", "kind": "pod", "mechanism": "m"}, "skip"],
                    "no_incident": True,
                    "onset": "10:00",
                    "impact": "errors",
                    "confidence": "high",
                    "ruled_out": ["dns", "disk"],
                    "next_steps": ["roll back"],
                }
            },
            None,
            "Cause 1 (stated): a (pod) - m\nNo incident found.\nOnset: 10:00\nImpact: errors\nConfidence: high\nRuled out: dns; disk\nNext steps: roll back\n\nBody.",
        ),
        ({"finding": {"markdown": "Body.", "root_cause": {"component": "cart", "kind": "pod", "summary": "crash"}}}, None, "Root cause: cart (pod) - crash\n\nBody."),
        ({"state": "succeeded"}, None, "The run finished without saving a finding."),
        ({"state": "failed", "failure_code": "budget_exhausted", "error": "Spent it."}, None, "The run ended failed (budget_exhausted) with no answer. Spent it."),
        ({}, None, "The run ended unknown (unknown) with no answer."),
    ],
)
def test_the_answer_is_the_finding_led_by_its_structured_lines_or_why_there_is_none(request_, saved, text):
    assert atif.answer_text(request_, saved) == text


def test_a_trajectory_has_the_task_one_step_per_tool_call_and_the_answer_last(finished_request):
    trajectory = atif.build_trajectory(
        finished_request, "What is the 5xx share?", agent_name="observebase", agent_version="0.1.0", model_name="anthropic/m", extra_usage=atif.Usage(output_tokens=7, cost_usd=0.01, model_calls=1)
    )
    steps = trajectory["steps"]
    assert (trajectory["schema_version"], trajectory["session_id"], trajectory["agent"]) == ("ATIF-v1.7", finished_request["id"], {"name": "observebase", "version": "0.1.0", "model_name": "anthropic/m"})
    assert [step["source"] for step in steps] == ["user", "agent", "agent", "agent"]
    assert steps[0]["message"] == "What is the 5xx share?"
    assert steps[2]["tool_calls"] == [{"tool_call_id": "call-2", "function_name": "query_range", "arguments": {"phase": "query"}}]
    assert steps[2]["observation"]["results"][0]["content"] == "error: The query was refused"
    assert steps[-1] == {"step_id": 4, "source": "agent", "message": finished_request["finding"]["markdown"], "model_name": "anthropic/m", "timestamp": "2026-11-20T10:05:30Z"}
    metrics = trajectory["final_metrics"]
    assert (metrics["total_prompt_tokens"], metrics["total_completion_tokens"], metrics["total_cached_tokens"], metrics["total_steps"]) == (1350, 207, 300, 4)
    assert metrics["total_cost_usd"] == pytest.approx(0.0223)
    assert metrics["extra"] == {"model_calls": 4, "tool_calls": 2, "state": "succeeded", "failure_code": None, "as_of": "2026-11-20T10:00:00Z", "added_model_calls": 1}


def test_a_trajectory_without_a_model_or_an_end_leaves_those_fields_out():
    trajectory = atif.build_trajectory({"id": "r", "created_at": "t0", "state": "running"}, "q", agent_name="a", agent_version="1", model_name=None)
    assert trajectory["agent"] == {"name": "a", "version": "1"}
    assert trajectory["steps"][-1] == {"step_id": 2, "source": "agent", "message": "The run ended running (running) with no answer."}
    assert "added_model_calls" not in trajectory["final_metrics"]["extra"]


def test_a_replay_fixture_is_the_template_with_the_task_statement_as_its_prompt(tmp_path: Path):
    tasks = tmp_path / "tasks"
    (tasks / "promql-error-rate").mkdir(parents=True)
    (tasks / "promql-error-rate" / "instruction.md").write_text("  What is the error rate?\n")
    assert replay.main(["--tasks", str(tasks), "--task", "promql-error-rate", "--out", str(tmp_path / "out")]) == 0
    fixture = json.loads((tmp_path / "out" / "promql-error-rate.json").read_text())
    assert fixture == {**json.loads(replay.TEMPLATE.read_text()), "prompt": "What is the error rate?"}
    assert fixture["turns"][-1]["expect"] == [{"is_error": True}]


def test_fixtures_are_copied_readable_for_everyone(tmp_path: Path):
    source = tmp_path / "source"
    source.mkdir()
    (source / "a.json").write_text("{}")
    (source / "notes.txt").write_text("skip")
    (source / "a.json").chmod(0o600)
    replay.copy_fixtures(source, tmp_path / "copy")
    assert [path.name for path in (tmp_path / "copy").iterdir()] == ["a.json"]
    assert stat.S_IMODE((tmp_path / "copy" / "a.json").stat().st_mode) == 0o644
    assert stat.S_IMODE((tmp_path / "copy").stat().st_mode) == 0o755


def test_a_fixture_is_rekeyed_to_the_prompt_the_run_is_sent(tmp_path: Path):
    (tmp_path / "task.json").write_text(json.dumps({"prompt": "Question?", "turns": []}))
    assert replay.rekey(tmp_path, "task", "Question?", "Question?") is None
    assert replay.rekey(tmp_path, "other", "Question?", "Question? Note.") is None
    assert replay.rekey(tmp_path, "task", "Another?", "Another? Note.") is None
    sent = replay.rekey(tmp_path, "task", "Question?\n", "Question?\n\nNote.\n")
    assert sent == tmp_path / "task-sent.json"
    assert json.loads(sent.read_text()) == {"prompt": "Question?\n\nNote.", "turns": []}
