import asyncio
import functools
import itertools
import json
import shlex
from pathlib import Path
from typing import Any

import pytest
from harbor.environments.base import ExecResult
from harbor.models.agent.context import AgentContext

from observebase_bench import adapter, agent, api, model_call, o11y
from observebase_bench.atif import Usage
from observebase_bench.ledger import SpendCapReached

STORE_ENV = {"PROMETHEUS_URL": "http://prometheus:9090", "LOKI_URL": "http://loki:3100", "TEMPO_URL": "http://tempo:3200"}


def test_the_stores_come_from_the_task_environment():
    assert o11y.Stores.from_env(STORE_ENV) == o11y.Stores("http://prometheus:9090", "http://loki:3100", "http://tempo:3200")
    with pytest.raises(o11y.UnsupportedTask, match="sets no LOKI_URL, TEMPO_URL"):
        o11y.Stores.from_env({"PROMETHEUS_URL": "x", "LOKI_URL": ""})


@pytest.mark.parametrize(
    ("category", "kind"),
    [("investigation", "investigate"), ("prometheus_query", "ask"), ("tempo_query", "ask"), ("grafana_api", "ask"), ("dashboarding", "build")],
)
def test_each_category_runs_as_one_kind_of_run(category, kind):
    assert o11y.run_kind(o11y.category_of(f'[metadata]\ncategory = "{category}"\n')) == kind


def test_an_unknown_or_missing_category_is_unsupported():
    with pytest.raises(o11y.UnsupportedTask, match="no metadata.category"):
        o11y.category_of("[metadata]\n")
    with pytest.raises(o11y.UnsupportedTask, match="'alerting' is not one"):
        o11y.run_kind("alerting")


def test_a_question_rides_on_an_observation_to_carry_as_of_and_an_investigation_does_not():
    assert o11y.start_body("investigation", "Why?", "T", None) == {"kind": "investigate", "prompt": "Why?", "as_of": "T"}
    assert o11y.start_body("loki_query", "How many?", "T", "obs") == {"kind": "ask", "prompt": "How many?", "as_of": "T", "observation_id": "obs"}
    with pytest.raises(o11y.UnsupportedTask, match="needs an observation"):
        o11y.start_body("loki_query", "How many?", "T", None)
    with pytest.raises(o11y.UnsupportedTask, match="dashboard_body"):
        o11y.start_body("dashboarding", "Build", "T", None)


def test_a_dashboard_task_builds_or_revises_the_dashboard_its_statement_names():
    titles = {"a": "Shop", "b": "Shop Overview", "c": "API"}
    assert o11y.target_dashboard("Add a panel to the shop overview dashboard.", titles) == "b"
    assert o11y.target_dashboard("Add an API latency panel.", titles) is None
    assert o11y.dashboard_body("Build it", None) == {"kind": "ask", "prompt": "Build it"}
    assert o11y.dashboard_body("Change it", "dash-1") == {"kind": "revise", "dashboard_id": "dash-1", "prompt": "Change it"}


def write_tasks(root: Path, categories: dict[str, str]) -> Path:
    for task, category in categories.items():
        (root / task).mkdir(parents=True)
        (root / task / "task.toml").write_text(f'[metadata]\ncategory = "{category}"\n')
    return root


def test_include_flags_name_every_runnable_task_or_only_the_subset(tmp_path: Path, capsys):
    tasks = write_tasks(tmp_path, {"promql-error-rate": "prometheus_query", "custom": "investigation", "alerts": "alerting"})
    assert o11y.main(["include-flags", "--tasks", str(tasks)]) == 0
    assert o11y.main(["include-flags", "--tasks", str(tasks), "--subset"]) == 0
    assert capsys.readouterr().out.splitlines() == [
        "--include-task-name custom --include-task-name promql-error-rate",
        "--include-task-name promql-error-rate",
    ]
    assert len(o11y.SUBSET) == 10


def test_printenv_output_is_read_into_variables():
    assert agent.read_environment("A=1\nB=x=y\nnot a variable\nEMPTY=\n") == {"A": "1", "B": "x=y", "EMPTY": ""}


class TaskEnvironment:
    def __init__(self, root: Path, name: str, category: str, env: dict[str, str], routes: dict[tuple[str, str], list[Any]] | None = None):
        self.environment_name = name
        self.environment_dir = root / name / "environment"
        self.environment_dir.mkdir(parents=True)
        (self.environment_dir.parent / "task.toml").write_text(f'[metadata]\ncategory = "{category}"\n')
        self.env = env
        self.routes = routes or {}
        self.files: dict[str, bytes] = {}
        self.grafana: list[tuple[str, str, Any]] = []

    async def exec(self, command: str, **_: Any) -> ExecResult:
        if command == "printenv":
            return ExecResult(stdout="".join(f"{name}={value}\n" for name, value in self.env.items()), return_code=0)
        words = shlex.split(command.split("; rm -f")[0])
        method, path = words[words.index("-X") + 1], "/" + words[-1].split("://", 1)[1].split("/", 1)[1]
        body = json.loads(self.files[words[words.index("--data-binary") + 1][1:]]) if "--data-binary" in words else None
        self.grafana.append((method, path, body))
        status, reply = self.routes[(method, path)].pop(0)
        return ExecResult(stdout=f"{json.dumps(reply)}\n{status}", return_code=0)

    async def upload_file(self, source: Path, target: str) -> None:
        self.files[target] = Path(source).read_bytes()


class FakeServer:
    def __init__(self, runs: list[dict[str, Any]], versions: dict[tuple[str, int], dict[str, Any]] | None = None, proposals: dict[str, dict[str, Any]] | None = None):
        self.runs = runs
        self.versions = versions or {}
        self.proposals = proposals or {}
        self.started: list[dict[str, Any]] = []
        self.observations: list[str] = []
        self.imported: list[str] = []

    def create_observation(self, title: str) -> str:
        self.observations.append(title)
        return "obs-1"

    def start_run(self, body: dict[str, Any]) -> str:
        self.started.append(body)
        return f"run-{len(self.started)}"

    def get_run(self, run_id: str) -> dict[str, Any]:
        return {"id": run_id, "created_at": "2026-11-20T10:00:00Z", **self.runs[int(run_id.removeprefix("run-")) - 1]}

    def cancel_run(self, run_id: str) -> None:
        self.runs[int(run_id.removeprefix("run-")) - 1]["canceled"] = True

    def import_grafana(self, entry: dict[str, Any]) -> dict[str, Any]:
        uid = entry["dashboard"]["uid"]
        if uid == "broken":
            raise api.ApiError(400, "the dashboard does not convert")
        self.imported.append(uid)
        return {"dashboard": {"id": f"dash-{uid}"}, "version": {"version": 1}}

    def dashboard_version(self, dashboard_id: str, version: int) -> dict[str, Any]:
        return {"spec": self.versions[(dashboard_id, version)]}

    def proposal(self, proposal_id: str) -> dict[str, Any]:
        return {"spec": self.proposals[proposal_id]}


class FakeStack:
    started: list["FakeStack"] = []

    def __init__(self, config, datasources: str, logs_dir: Path, llm_key: str | None, extra_files=None):
        self.config, self.datasources, self.logs_dir, self.llm_key = config, datasources, logs_dir, llm_key
        self.base_url, self.key = "http://127.0.0.1:1", "obk_test"
        self.fixtures: list[str] = []
        self.stopped = False

    async def start(self) -> None:
        FakeStack.started.append(self)

    def stop(self) -> None:
        if self.config.replay_dir is not None:
            self.fixtures = sorted(path.name for path in self.config.replay_dir.iterdir())
        self.stopped = True


@pytest.fixture
def harness(monkeypatch, tmp_path: Path):
    FakeStack.started = []
    pulled: list[str] = []
    monkeypatch.setattr(agent, "Stack", FakeStack)
    monkeypatch.setattr(agent, "ensure_image", pulled.append)
    monkeypatch.setattr(adapter, "wait_for_terminal", functools.partial(api.wait_for_terminal, clock=itertools.count(0, 1000).__next__, sleep=lambda _: None))
    key_file = tmp_path / "anthropic.key"
    key_file.write_text("sk-test\n")

    def make(server: FakeServer, model: str = "replay/replay", **options: Any) -> agent.ObservebaseAgent:
        monkeypatch.setattr(agent, "Client", lambda base_url, key: server)
        return agent.ObservebaseAgent(logs_dir=tmp_path / "trial-1" / "agent", model_name=model, extra_env={adapter.LLM_KEY_FILE_ENV: str(key_file)}, server_image="server:test", **options)

    make.pulled = pulled
    return make


def answered(markdown: str = "The error rate is 2.1%.", **usage: Any) -> dict[str, Any]:
    return {"state": "succeeded", "finished_at": "2026-11-20T10:01:00Z", "steps": [], "usage": {"input_tokens": 100, "output_tokens": 10, "cost_usd": 0.01, **usage}, "finding": {"markdown": markdown}}


def run_agent(subject: agent.ObservebaseAgent, environment: TaskEnvironment, instruction: str = "What is the error rate?") -> AgentContext:
    context = AgentContext()
    asyncio.run(subject.setup(environment))
    asyncio.run(subject.run(instruction, environment, context))
    return context


def test_setup_refuses_a_trial_once_the_job_spend_cap_is_reached(harness, tmp_path: Path):
    ledger = tmp_path / "spend.jsonl"
    ledger.write_text('{"trial": "earlier", "cost_usd": 1.0}\n')
    subject = harness(FakeServer([]), spend_cap_usd=1, ledger_path=str(ledger))
    with pytest.raises(SpendCapReached):
        asyncio.run(subject.setup(TaskEnvironment(tmp_path, "t", "investigation", {})))


def test_a_store_question_is_asked_on_a_throwaway_observation_as_of_the_scenario_time(harness, tmp_path: Path):
    server = FakeServer([answered()])
    ledger = tmp_path / "spend.jsonl"
    subject = harness(server, replay_dir=str(Path(adapter.__file__).parents[1] / "fixtures"), spend_cap_usd=5, ledger_path=str(ledger), investigation_calls=20)
    environment = TaskEnvironment(tmp_path, "promql-error-rate", "prometheus_query", {**STORE_ENV, "O11Y_SCENARIO_TIME_ISO": "2026-11-20T10:00:00Z"})
    context = run_agent(subject, environment)
    stack = FakeStack.started[0]
    assert harness.pulled == ["server:test", agent.POSTGRES_IMAGE]
    assert server.observations == ["o11y-bench promql-error-rate"]
    assert server.started == [{"kind": "ask", "prompt": "What is the error rate?", "as_of": "2026-11-20T10:00:00Z", "observation_id": "obs-1"}]
    assert (stack.config.llm_provider, stack.config.llm_model, stack.config.investigation_calls, stack.config.investigation_loop, stack.llm_key) == ("replay", None, 20, True, None)
    assert 'url: "http://loki:3100"' in stack.datasources and "grafanaUids" not in stack.datasources
    assert stack.stopped and "store-answer.json" in stack.fixtures
    trajectory = json.loads((subject.logs_dir / "trajectory.json").read_text())
    assert trajectory["steps"][-1]["message"] == "The error rate is 2.1%."
    assert json.loads((subject.logs_dir / "detail" / "run.json").read_text())["id"] == "run-1"
    assert (context.n_input_tokens, context.n_output_tokens, context.cost_usd) == (100, 10, 0.01)
    assert [json.loads(line)["trial"] for line in ledger.read_text().splitlines()] == ["trial-1"]


def test_an_investigation_past_its_wall_time_is_canceled_saved_and_raised(harness, tmp_path: Path):
    server = FakeServer([{"state": "running", "steps": []}])
    subject = harness(server)
    environment = TaskEnvironment(tmp_path, "incident-triage", "investigation", {**STORE_ENV, "O11Y_SCENARIO_TIME_ISO": "T"})
    with pytest.raises(api.RunTimeout):
        run_agent(subject, environment, "Why are checkouts failing?")
    assert server.started == [{"kind": "investigate", "prompt": "Why are checkouts failing?", "as_of": "T"}]
    assert server.runs[0]["canceled"] and FakeStack.started[0].stopped
    assert "with no answer" in json.loads((subject.logs_dir / "trajectory.json").read_text())["steps"][-1]["message"]


@pytest.mark.parametrize(
    ("category", "env", "message"),
    [
        ("investigation", {**STORE_ENV}, "sets no O11Y_SCENARIO_TIME_ISO"),
        ("investigation", {"O11Y_SCENARIO_TIME_ISO": "T"}, "sets no PROMETHEUS_URL"),
        ("grafana_api", {**STORE_ENV, "O11Y_SCENARIO_TIME_ISO": "T"}, "sets no GRAFANA_URL"),
    ],
)
def test_a_task_environment_without_its_stores_time_or_grafana_is_unsupported(harness, tmp_path: Path, category, env, message):
    with pytest.raises(o11y.UnsupportedTask, match=message):
        run_agent(harness(FakeServer([])), TaskEnvironment(tmp_path, "t", category, env))
    assert FakeStack.started == []


GRAFANA_ENV = {**STORE_ENV, "O11Y_SCENARIO_TIME_ISO": "2026-11-20T10:00:00Z", "GRAFANA_URL": "http://grafana:3000"}
GRAFANA_DATASOURCES = [{"uid": "PBFA97CFB590B2093", "name": "Prometheus", "type": "prometheus", "isDefault": True}]
SHOP = {"dashboard": {"uid": "shop", "title": "Shop Overview", "panels": [{"id": 1, "type": "stat", "title": "Errors", "gridPos": {"h": 8, "w": 12, "x": 0, "y": 0}}]}, "meta": {"folderUid": "f1"}}


def grafana_routes(*extra: tuple[tuple[str, str], list[Any]]) -> dict[tuple[str, str], list[Any]]:
    return {
        ("GET", "/api/datasources"): [(200, GRAFANA_DATASOURCES)],
        ("GET", "/api/search?type=dash-db&limit=5000"): [(200, [{"uid": "shop"}, {"uid": "broken"}])],
        ("GET", "/api/dashboards/uid/broken"): [(200, {"dashboard": {"uid": "broken", "title": "Broken"}})],
        **dict(extra),
    }


def test_a_grafana_question_imports_the_dashboards_and_sends_the_grafana_note(harness, tmp_path: Path):
    server = FakeServer([answered("Prometheus is the default.")])
    replay_dir = tmp_path / "fixtures"
    replay_dir.mkdir()
    (replay_dir / "datasource-default.json").write_text(json.dumps({"prompt": "Which datasource is default?"}))
    subject = harness(server, replay_dir=str(replay_dir))
    environment = TaskEnvironment(tmp_path, "datasource-default", "grafana_api", GRAFANA_ENV, grafana_routes((("GET", "/api/dashboards/uid/shop"), [(200, SHOP)])))
    run_agent(subject, environment, "Which datasource is default?")
    prompt = server.started[0]["prompt"]
    assert prompt.startswith("Which datasource is default?\n\nContext from the Grafana instance")
    assert "- title Shop Overview; uid shop (imported here as dashboard dash-shop)" in prompt
    assert "- title Broken; uid broken\n" in prompt + "\n"
    assert 'grafanaUids: ["PBFA97CFB590B2093", "Prometheus"]' in FakeStack.started[0].datasources
    assert FakeStack.started[0].fixtures == ["datasource-default-sent.json", "datasource-default.json"]
    assert json.loads((subject.logs_dir / "detail" / "grafana-imports.json").read_text()) == [
        {"grafana_uid": "shop", "title": "Shop Overview", "dashboard_id": "dash-shop", "version": 1},
        {"grafana_uid": "broken", "title": "Broken", "error": "HTTP 400: the dashboard does not convert"},
    ]


BEFORE_SPEC = {"title": "Shop Overview", "panels": [{"id": "p1", "type": "stat", "title": "Errors"}]}
AFTER_SPEC = {"title": "Shop Overview", "panels": [{"id": "p1", "type": "stat", "title": "Errors"}, {"id": "latency", "type": "timeseries", "title": "Latency"}]}
LATENCY_PANEL = {"type": "timeseries", "title": "Latency", "datasource": {"uid": "PBFA97CFB590B2093"}, "targets": [{"refId": "A", "expr": "histogram_quantile(0.99, rate(x[5m]))"}]}


def test_a_build_that_asks_on_an_existing_dashboard_is_revised_and_written_back_to_grafana(harness, tmp_path: Path, monkeypatch):
    calls = []

    def call_model(provider, model, key, system, messages, timeout):
        calls.append((provider, model, key))
        text = json.dumps({"panels": [{"spec_id": "latency", "panel": LATENCY_PANEL}]})
        return model_call.ModelReply(text=text, usage=Usage(input_tokens=1000, output_tokens=100, model_calls=1), request={"model": model}, response={"id": "msg"})

    monkeypatch.setattr(model_call, "call_model", call_model)
    build = {**answered("Change the shop dashboard instead."), "finding": {"markdown": "Use Shop Overview.", "ask_on": {"dashboard_id": "dash-shop"}}}
    revise = {**answered("Added the latency panel.", cost_usd=0.02), "dashboard_id": "dash-shop", "base_version": 1, "result_version": None, "result_kind": "proposal", "proposal_id": "prop-1"}
    server = FakeServer([build, revise], {("dash-shop", 1): BEFORE_SPEC}, {"prop-1": AFTER_SPEC})
    ledger = tmp_path / "spend.jsonl"
    subject = harness(server, "anthropic/claude-sonnet-5-5", spend_cap_usd=5, ledger_path=str(ledger))
    readback = {"dashboard": {**SHOP["dashboard"], "panels": [*SHOP["dashboard"]["panels"], {**LATENCY_PANEL, "id": 2, "gridPos": {"h": 8, "w": 12, "x": 0, "y": 8}}]}}
    routes = grafana_routes(
        (("GET", "/api/dashboards/uid/shop"), [(200, SHOP), (200, readback)]),
        (("POST", "/api/dashboards/db"), [(200, {"uid": "shop"})]),
        (("POST", "/api/ds/query"), [(200, {"results": {"A": {"status": 200}}})]),
    )
    environment = TaskEnvironment(tmp_path, "add-latency-panel", "dashboarding", GRAFANA_ENV, routes)
    context = run_agent(subject, environment, "Add a p99 latency panel.")
    assert server.started == [{"kind": "ask", "prompt": "Add a p99 latency panel."}, {"kind": "revise", "dashboard_id": "dash-shop", "prompt": "Add a p99 latency panel."}]
    assert calls == [("anthropic", "claude-sonnet-5-5", "sk-test")]
    detail = subject.logs_dir / "detail"
    assert json.loads((detail / "run-build.json").read_text())["id"] == "run-1"
    assert json.loads((detail / "grafana-call-1-request.json").read_text()) == {"model": "claude-sonnet-5-5"}
    outcome = json.loads((detail / "grafana-write.json").read_text())
    assert (outcome["target_grafana_uid"], outcome["saved_uid"], outcome["model_calls"], outcome["error"]) == ("shop", "shop", 1, None)
    assert outcome["attempts"][0]["placed"] == {"latency": 2}
    saved = next(body for method, path, body in environment.grafana if path == "/api/dashboards/db")
    assert (saved["folderUid"], [panel["id"] for panel in saved["dashboard"]["panels"]]) == ("f1", [1, 2])
    answer = json.loads((subject.logs_dir / "trajectory.json").read_text())["steps"][-1]["message"]
    assert answer.startswith('Saved the Grafana dashboard "Shop Overview" (uid shop).\nPanels added: "Latency" (timeseries)')
    write_cost = 1000 * 2.0 / 1e6 + 100 * 10.0 / 1e6
    assert context.cost_usd == pytest.approx(0.01 + 0.02 + write_cost)
    assert [json.loads(line)["cost_usd"] for line in ledger.read_text().splitlines()] == [0.01, 0.02, pytest.approx(write_cost)]


@pytest.mark.parametrize(
    ("instruction", "run", "started", "skipped"),
    [
        ("Rename a panel on Shop Overview.", answered(), {"kind": "revise", "dashboard_id": "dash-shop"}, "the replay model has no model to write Grafana JSON with"),
        ("Build a new dashboard.", answered(), {"kind": "ask"}, "the run saved no dashboard"),
    ],
)
def test_a_dashboard_task_writes_nothing_back_without_a_saved_dashboard_or_a_real_model(harness, tmp_path: Path, instruction, run, started, skipped):
    server = FakeServer([run], {("dash-shop", 1): BEFORE_SPEC})
    routes = grafana_routes((("GET", "/api/dashboards/uid/shop"), [(200, SHOP)]))
    run_agent(harness(server), TaskEnvironment(tmp_path, "t", "dashboarding", GRAFANA_ENV, routes), instruction)
    assert server.started == [{**started, "prompt": instruction}]
    outcome = json.loads((tmp_path / "trial-1" / "agent" / "detail" / "grafana-write.json").read_text())
    assert (outcome["skipped"], outcome["model_calls"]) == (skipped, 0)
