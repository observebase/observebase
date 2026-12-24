import asyncio
import functools
import itertools
import json
import stat
import subprocess
from pathlib import Path
from types import SimpleNamespace
from typing import Any

import pytest
from harbor.models.agent.context import AgentContext

from observebase_bench import adapter, api, orca, orca_agent
from observebase_bench.ledger import SpendCapReached

NETWORK = "otel-0123456789ab_default"
TASK_TOML = "[metadata]\ncurrent = 2026-04-03T14:05:00\n"


class Docker:
    def __init__(self, health: list[str] | None = None, failing: set[str] = frozenset(), networks: dict[str, Any] | None = None):
        self.health = health or ["healthy"]
        self.failing = failing
        self.networks = networks if networks is not None else {"container-1": {NETWORK: {}, "bridge": {}}}
        self.calls: list[list[str]] = []

    def __call__(self, args, **kwargs):
        self.calls.append(list(args))
        verb = args[1]
        stdout = ""
        if verb == "inspect" and "{{json .NetworkSettings.Networks}}" in args:
            stdout = json.dumps({name: {} for name in self.networks.get(args[2], {})})
        elif verb == "inspect":
            stdout = self.health.pop(0) if len(self.health) > 1 else self.health[0]
        elif verb == "ps":
            stdout = "container-2\n"
        elif verb == "logs":
            stdout = "codeserver listening\n"
        elif verb == "cp":
            code = Path(args[3]) / "opentelemetry-demo"
            code.mkdir()
            (code / "flags.json").write_text("{}")
            (code / "flags.json").chmod(0o600)
        failed = verb in self.failing or (verb == "inspect" and args[2] not in self.networks and "{{json .NetworkSettings.Networks}}" in args)
        return SimpleNamespace(returncode=1 if failed else 0, stdout=stdout if kwargs.get("text") else stdout.encode(), stderr=f"{verb} failed" if failed else "")


@pytest.fixture
def docker(monkeypatch):
    fake = Docker()
    monkeypatch.setattr(subprocess, "run", fake)
    monkeypatch.setattr(orca_agent, "time", SimpleNamespace(monotonic=itertools.count(0, 1).__next__, sleep=lambda _: None))
    return fake


def test_an_image_is_present_when_docker_can_inspect_it(docker):
    assert orca_agent.image_present("codeserver:local") is True
    docker.failing = {"image"}
    assert orca_agent.image_present("codeserver:local") is False


def test_the_copied_source_is_made_readable_for_the_code_server(tmp_path: Path):
    (tmp_path / "src").mkdir()
    (tmp_path / "src" / "main.go").write_text("package main")
    (tmp_path / "src" / "main.go").chmod(0o600)
    (tmp_path / "src").chmod(0o700)
    (tmp_path / "link").symlink_to(tmp_path / "missing")
    orca_agent.make_readable(tmp_path)
    assert stat.S_IMODE((tmp_path / "src" / "main.go").stat().st_mode) == 0o644
    assert stat.S_IMODE((tmp_path / "src").stat().st_mode) == 0o755


def test_the_code_server_waits_for_healthy_and_keeps_its_log_when_stopped(docker, tmp_path: Path):
    docker.health = ["starting", "healthy"]
    code_server = orca_agent.CodeServer("codeserver:local", NETWORK, tmp_path, tmp_path / "logs")
    code_server.start()
    assert docker.calls[0][1:3] == ["run", "-d"] and code_server.name in docker.calls[0]
    code_server.stop()
    assert (tmp_path / "logs" / "codeserver.log").read_text() == "codeserver listening\n"
    assert docker.calls[-1] == ["docker", "rm", "-f", code_server.name]


@pytest.mark.parametrize(
    ("health", "failing", "message"),
    [(["exited"], set(), "is exited: codeserver listening"), (["starting"], set(), "is starting"), ([""], {"inspect", "logs"}, "is not running: $"), (["healthy"], {"run"}, "starting the code server img failed: run failed")],
)
def test_a_code_server_that_does_not_become_healthy_is_reported(docker, tmp_path: Path, health, failing, message):
    docker.health, docker.failing = health, failing
    with pytest.raises(orca_agent.CodeContextUnavailable, match=message):
        orca_agent.CodeServer("img", NETWORK, tmp_path, tmp_path).start(timeout_sec=3)


class Tools:
    def __init__(self, *answers: Any):
        self.answers = list(answers)

    def mcp_tools(self, uid: str):
        answer = self.answers.pop(0) if len(self.answers) > 1 else self.answers[0]
        if isinstance(answer, Exception):
            raise answer
        return answer


APPROVED = [{"name": name, "state": "approved"} for name in orca.CODE_TOOLS]


@pytest.mark.parametrize(
    ("answers", "message"),
    [
        ((api.ApiError(500, "boom"),), "listing the tools of orca-code failed: HTTP 500"),
        (([{"name": "grep", "state": "pending"}],), "were not approved within 0 seconds: list_dir is missing, read_file is missing, grep is pending"),
    ],
)
def test_the_code_tools_must_be_approved_before_the_run(answers, message):
    with pytest.raises(orca_agent.CodeContextUnavailable, match=message):
        orca_agent.wait_for_code_tools(Tools(*answers), timeout_sec=0, sleep=lambda _: None)


def test_waiting_for_the_code_tools_polls_until_they_are_approved():
    slept = []
    orca_agent.wait_for_code_tools(Tools([], APPROVED), timeout_sec=60, sleep=slept.append)
    assert slept == [2]


def test_docker_lookups_fail_with_what_they_were_doing(docker, tmp_path: Path):
    assert orca_agent.stdout_of(SimpleNamespace(return_code=0, stdout=" id \n", stderr=""), "x") == "id"
    with pytest.raises(orca.UnsupportedTask, match="reading failed with 2: denied"):
        orca_agent.stdout_of(SimpleNamespace(return_code=2, stdout="", stderr="denied"), "reading")
    with pytest.raises(orca.UnsupportedTask, match="docker inspect nope failed"):
        orca_agent.host_networks("nope")
    docker.failing = {"cp", "ps"}
    with pytest.raises(orca.UnsupportedTask, match="docker cp of /app/opentelemetry-demo failed"):
        orca_agent.copy_code_out("container-1", tmp_path)
    with pytest.raises(orca.UnsupportedTask, match="expected one main container in compose project p: ps failed"):
        orca_agent.container_by_project("p")


class Environment:
    def __init__(self, root: Path, hostname: str = "container-1", copy_code: int = 0):
        self.environment_dir = root / "task" / "environment"
        self.environment_dir.mkdir(parents=True)
        (self.environment_dir.parent / "task.toml").write_text(TASK_TOML)
        self.session_id = "Orca-Task__Abc"
        self.hostname, self.copy_code = hostname, copy_code
        self.commands: list[str] = []
        self.uploads: dict[str, str] = {}

    async def exec(self, command: str, timeout_sec: int | None = None, **_: Any):
        self.commands.append(command)
        if command.startswith("until"):
            return SimpleNamespace(return_code=0, stdout="export PROMETHEUS_URL=http://prometheus:9090\nexport OPENSEARCH_URL=http://opensearch:9200\n", stderr="")
        if command == "cat /etc/hostname":
            return SimpleNamespace(return_code=0, stdout=self.hostname + "\n", stderr="")
        return SimpleNamespace(return_code=self.copy_code, stdout="", stderr="cp: read-only file system" if self.copy_code else "")

    async def upload_file(self, source: Path, target: str) -> None:
        self.uploads[target] = Path(source).read_text()


class Server:
    def __init__(self, run: dict[str, Any], tools: Any = APPROVED):
        self.run, self.tools = run, tools
        self.started: list[dict[str, Any]] = []

    def mcp_tools(self, uid: str):
        return self.tools

    def start_run(self, body: dict[str, Any]) -> str:
        self.started.append(body)
        return "run-1"

    def get_run(self, run_id: str) -> dict[str, Any]:
        return {"id": run_id, "created_at": "T0", **self.run}

    def cancel_run(self, run_id: str) -> None:
        self.run["state"] = "canceled"


class Stack:
    made: list["Stack"] = []

    def __init__(self, config, datasources, logs_dir, llm_key, extra_files=None):
        self.config, self.datasources, self.llm_key, self.extra_files = config, datasources, llm_key, extra_files
        self.base_url, self.key, self.stopped = "http://127.0.0.1:1", "obk", False
        Stack.made.append(self)

    async def start(self) -> None:
        pass

    def stop(self) -> None:
        self.stopped = True


FINDING = {
    "state": "succeeded",
    "usage": {"input_tokens": 10, "output_tokens": 2, "cost_usd": 0.5},
    "finding": {"markdown": "The cart flag was on.", "causes": [{"component": "cart", "mechanism": "fails", "trigger": {"kind": "feature_flag", "key": "cartFailure"}}]},
}


@pytest.fixture
def make_agent(monkeypatch, docker, tmp_path: Path):
    Stack.made = []
    pulled: list[str] = []
    monkeypatch.setattr(orca_agent, "Stack", Stack)
    monkeypatch.setattr(orca_agent, "ensure_image", pulled.append)
    monkeypatch.setattr(adapter, "wait_for_terminal", functools.partial(api.wait_for_terminal, clock=itertools.count(0, 1000).__next__, sleep=lambda _: None))

    def make(server: Server, model: str = "replay/replay", extra_env: dict[str, str] | None = None, **options: Any) -> orca_agent.OrcaAgent:
        monkeypatch.setattr(orca_agent, "Client", lambda base_url, key: server)
        return orca_agent.OrcaAgent(tmp_path / "trial-1" / "agent", model, extra_env=extra_env or {}, **options)

    make.pulled = pulled
    return make


def run_agent(subject: orca_agent.OrcaAgent, environment: Environment) -> AgentContext:
    context = AgentContext()
    asyncio.run(subject.setup(environment))
    asyncio.run(subject.run("What broke in the shop?", environment, context))
    return context


def test_a_trial_runs_the_code_server_beside_the_task_and_writes_the_report(make_agent, docker, tmp_path: Path):
    server = Server(dict(FINDING))
    ledger = tmp_path / "spend.jsonl"
    subject = make_agent(server, codeserver_image="code:test", server_image="srv:test", spend_cap_usd=5, ledger_path=str(ledger))
    environment = Environment(tmp_path)
    context = run_agent(subject, environment)
    assert make_agent.pulled == ["srv:test", orca_agent.POSTGRES_IMAGE]
    body = server.started[0]
    assert (body["kind"], body["as_of"]) == ("investigate", "2026-04-03T18:05:00Z")
    assert body["prompt"].startswith("What broke in the shop?\n\nNotes for this harness:") and "the MCP source `orca-code`" in body["prompt"]
    stack = Stack.made[0]
    assert stack.config.network == NETWORK and stack.config.extra_env == orca.code_settings()
    assert stack.extra_files == orca.code_files() and "spans: jaeger" in stack.datasources and stack.stopped
    run_code = next(call for call in docker.calls if call[1] == "run")
    assert run_code[-5] == "code:test" and run_code[run_code.index("--network") + 1] == NETWORK
    report = orca.report_for(server.get_run("run-1"))
    logs = subject.logs_dir
    assert environment.uploads == {orca_agent.REPORT_STAGING: report}
    assert environment.commands[-1] == f"cp {orca_agent.REPORT_STAGING} /app/report.md && test -s /app/report.md"
    assert (logs / "report.md").read_text() == report and "Triggered by the feature flag `cartFailure`" in report
    assert json.loads((logs / "run.json").read_text())["id"] == "run-1"
    assert json.loads((logs / "trajectory.json").read_text())["steps"][-1]["message"].startswith("Cause 1 (stated): cart")
    notes = (logs / "notes.txt").read_text().splitlines()
    assert notes[0] == orca.SPANS_NOTE_LINE and notes[-1] == orca.code_note_line(subject.options)
    assert (logs / "codeserver.log").read_text() == "codeserver listening\n"
    assert (context.n_input_tokens, context.cost_usd) == (10, 0.5)
    assert [json.loads(line)["trial"] for line in ledger.read_text().splitlines()] == ["trial-1"]


def test_the_main_container_is_found_by_its_compose_project_when_it_reports_no_hostname(make_agent, docker, tmp_path: Path):
    docker.networks = {"container-2": {NETWORK: {}}}
    run_agent(make_agent(Server(dict(FINDING)), code_context="off"), Environment(tmp_path, hostname=""))
    ps = next(call for call in docker.calls if call[1] == "ps")
    assert "label=com.docker.compose.project=orca-task__abc" in ps
    assert Stack.made[0].config.network == NETWORK and Stack.made[0].extra_files is None


@pytest.mark.parametrize(
    ("run", "copy_code", "error", "message"),
    [
        ({"state": "failed", "failure_code": "budget_exhausted"}, 0, orca_agent.RunEndedWithoutFinding, "ended budget_exhausted with no finding"),
        ({"state": "running"}, 0, api.RunTimeout, "still running"),
        (dict(FINDING), 1, orca_agent.ReportNotWritten, "failed with 1: cp: read-only file system"),
    ],
)
def test_a_trial_without_a_written_report_raises_so_harbor_skips_the_verifier(make_agent, tmp_path: Path, run, copy_code, error, message):
    server = Server(run)
    subject = make_agent(server, code_context="off")
    with pytest.raises(error, match=message):
        run_agent(subject, Environment(tmp_path, copy_code=copy_code))
    assert (subject.logs_dir / "run.json").is_file() and Stack.made[0].stopped
    assert "source code" not in server.started[0]["prompt"]


def test_an_empty_report_is_written_for_no_incident(make_agent, tmp_path: Path):
    environment = Environment(tmp_path)
    run_agent(make_agent(Server({"state": "succeeded", "finding": {"markdown": "Fine.", "no_incident": True}}), code_context="off"), environment)
    assert environment.uploads == {orca_agent.REPORT_STAGING: ""}
    assert environment.commands[-1].endswith("test -f /app/report.md")


def test_setup_refuses_a_missing_code_server_image_or_a_full_ledger(make_agent, docker, tmp_path: Path):
    docker.failing = {"image"}
    with pytest.raises(orca_agent.CodeContextUnavailable, match="code server image observebase-codeserver:local is not on this host"):
        asyncio.run(make_agent(Server({})).setup(Environment(tmp_path)))
    ledger = tmp_path / "spend.jsonl"
    ledger.write_text('{"cost_usd": 3}\n')
    with pytest.raises(SpendCapReached, match="spend cap of \\$2.00 is reached"):
        asyncio.run(make_agent(Server({}), code_context="off", spend_cap_usd=2, ledger_path=str(ledger)).setup(Environment(tmp_path / "b")))


def test_the_model_key_is_read_from_the_agent_environment(make_agent, tmp_path: Path):
    key = tmp_path / "key"
    key.write_text("sk\n")
    subject = make_agent(Server({}), "anthropic/claude-sonnet-5-5", extra_env={adapter.LLM_KEY_FILE_ENV: str(key)})
    assert (subject.name(), subject.version()) == ("observebase", "0.1.0")
    assert subject._llm_key("anthropic") == "sk"
    with pytest.raises(ValueError, match="OBSERVEBASE_BENCH_LLM_KEY_FILE in the environment or with --ae"):
        make_agent(Server({}), "anthropic/claude-sonnet-5-5")._llm_key("anthropic")
