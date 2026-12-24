import functools
import io
import itertools
import json
import subprocess
import urllib.error
import urllib.request
from contextlib import contextmanager
from pathlib import Path
from types import SimpleNamespace
from typing import Any

import pytest

from observebase_bench import adapter, api, sregym


def test_the_playbook_reads_the_cluster_only_when_kubectl_is_there():
    with_kubectl, without = sregym.playbook(), sregym.playbook(kubectl=False)
    assert with_kubectl.startswith("How to work:\n- Start from the telemetry") and "Never run apply" in with_kubectl
    assert sregym.NO_KUBECTL_STEP in without and "sregym-kubectl" not in without
    assert "\n\nHow to answer:\n- Fill causes with one entry per origin." in without


def test_the_app_is_read_from_get_app_with_its_namespaces_once_each():
    app = sregym.App.from_get_app({"app_name": " shop ", "namespace": "astronomy", "namespaces": ["astronomy", "kafka", "", 3], "descriptions": "A shop.", "stages": ["diagnosis", 2]})
    assert app == sregym.App("shop", "astronomy", ("astronomy", "kafka"), "A shop.", ("diagnosis", "2"))
    assert sregym.App.from_get_app({"app_name": "a", "namespace": "n", "description": None}).description == ""


@pytest.mark.parametrize(("data", "message"), [([], "answered list, not an object"), ({"app_name": "a"}, "no app_name or namespace"), ({"app_name": " ", "namespace": "n"}, "no app_name")])
def test_a_malformed_app_is_a_conductor_error(data, message):
    with pytest.raises(sregym.ConductorError, match=message):
        sregym.App.from_get_app(data)


def test_the_status_reads_the_stage_and_the_agent_time_left():
    assert sregym.Status.from_status({"stage": "diagnosis", "agent_remaining_seconds": 900}) == sregym.Status("diagnosis", 900.0)
    assert sregym.Status.from_status({"agent_remaining_seconds": "soon"}) == sregym.Status(None, None)
    with pytest.raises(sregym.ConductorError, match="GET /status answered str"):
        sregym.Status.from_status("ok")


@pytest.mark.parametrize(
    ("env", "conductor", "mcp"),
    [
        ({}, "http://127.0.0.1:8000", "http://host.docker.internal:9954/kubectl/sse"),
        ({"API_HOSTNAME": "0.0.0.0", "API_PORT": "8100", "MCP_SERVER_PORT": "9000"}, "http://127.0.0.1:8100", "http://host.docker.internal:9000/kubectl/sse"),
        ({"API_HOSTNAME": "conductor"}, "http://conductor:8000", "http://host.docker.internal:9954/kubectl/sse"),
    ],
)
def test_the_conductor_and_kubectl_urls_come_from_what_sregym_exports(env, conductor, mcp):
    assert (sregym.conductor_url(env), sregym.mcp_url(env)) == (conductor, mcp)


def test_the_server_may_call_only_the_kubectl_host():
    url = "http://host.docker.internal:9954/kubectl/sse"
    assert sregym.host_of(url) == "host.docker.internal"
    assert sregym.server_settings(url)[1] == ("OBSERVEBASE_OUTBOUND_DOMAINS", "host.docker.internal")
    sources = sregym.mcp_sources_yaml(url)
    assert "  - uid: sregym-kubectl\n" in sources and '    approve: ["exec_kubectl_cmd_safely"]\n' in sources
    assert sregym.datasources_yaml("http://p", "http://l").splitlines()[1:6] == ["  - uid: prometheus", "    type: prometheus", "    name: Prometheus", "    prometheus:", '      url: "http://p"']


class Reply(io.BytesIO):
    def __enter__(self):
        return self

    def __exit__(self, *exc):
        return False


def test_the_conductor_client_reads_the_app_and_status_and_submits_the_diagnosis(monkeypatch):
    sent = []
    replies = iter([{"app_name": "shop", "namespace": "n", "stages": ["diagnosis"]}, {"stage": "diagnosis"}, {"ok": True}])

    def urlopen(request, timeout):
        sent.append((request.get_method(), request.full_url, request.data and json.loads(request.data), timeout))
        return Reply(json.dumps(next(replies)).encode())

    monkeypatch.setattr(urllib.request, "urlopen", urlopen)
    conductor = sregym.Conductor("http://conductor:8000/")
    assert conductor.app().name == "shop"
    assert conductor.status().stage == "diagnosis"
    assert conductor.submit_diagnosis("Origin: x.") == {"ok": True}
    assert sent == [
        ("GET", "http://conductor:8000/get_app", None, 30),
        ("GET", "http://conductor:8000/status", None, 30),
        ("POST", "http://conductor:8000/submit", {"solution": "Origin: x.", "stage": "diagnosis"}, 330),
    ]


@pytest.mark.parametrize(
    ("error", "message"),
    [(urllib.error.HTTPError("u", 409, "Conflict", {}, io.BytesIO(b"wrong stage")), "POST /submit answered 409: wrong stage"), (ConnectionRefusedError("refused"), "POST /submit failed: refused")],
)
def test_a_conductor_that_fails_raises_a_conductor_error(monkeypatch, error, message):
    def urlopen(request, timeout):
        raise error

    monkeypatch.setattr(urllib.request, "urlopen", urlopen)
    with pytest.raises(sregym.ConductorError, match=message):
        sregym.Conductor("http://c").submit_diagnosis("x")


APP = sregym.App("astronomy-shop", "astronomy", ("astronomy",), "An online shop.", ("diagnosis",))


def test_the_question_names_the_app_its_namespaces_and_description_within_the_limit():
    text = sregym.question(APP)
    assert text.startswith("Users of the application astronomy-shop, which runs on Kubernetes in namespace astronomy, see it misbehave. Find the root cause.\n\nAbout the application: An online shop.\n\nHow to work:")
    several = sregym.App("hotel", "a", ("a", "b"), "", ())
    assert sregym.question(several, kubectl=False).startswith("Users of the application hotel, which runs on Kubernetes in namespaces a, b, see it misbehave. Find the root cause.\n\nHow to work:")
    long = sregym.question(sregym.App("shop", "n", ("n",), "word " * 2000, ()))
    assert len(long) == 4000 and "…\n\nHow to work" in long
    with pytest.raises(sregym.UnsupportedProblem, match="leave no room"):
        sregym.question(sregym.App("x" * 3600, "n", ("n",), "about", ()))
    with pytest.raises(sregym.UnsupportedProblem, match="over the server's 4000"):
        sregym.question(sregym.App("x" * 4000, "n", ("n",), "", ()))


def test_replay_fixtures_carry_the_question_with_and_without_kubectl():
    fixtures = sregym.replay_fixtures({"prompt": "x", "turns": []}, APP)
    assert fixtures == {"sregym-kubectl.json": {"prompt": sregym.question(APP), "turns": []}, "sregym-telemetry.json": {"prompt": sregym.question(APP, False), "turns": []}}


@pytest.mark.parametrize(
    ("value", "text"),
    [
        ({"kind": "deployment", "name": "cart", "namespace": "shop"}, "deployment cart in namespace shop"),
        ({"kind": "other", "name": "NetworkPolicy/deny-all", "namespace": "shop"}, "NetworkPolicy deny-all in namespace shop"),
        ({"kind": "other", "name": "kafka/Service/broker"}, "Service broker in namespace kafka"),
        ({"kind": "other", "name": "valkey"}, "valkey"),
        ({"kind": "pod"}, None),
        ("shop/Deployment/cart", "Deployment cart in namespace shop"),
        ("Service/frontend", "Service frontend"),
        (" the cart service ", "the cart service"),
        ("", None),
        (7, None),
    ],
)
def test_a_component_is_written_as_kind_name_and_namespace(value, text):
    assert sregym.component_text(value) == text


def test_the_diagnosis_names_each_stated_origin_with_its_scope_and_leaves_guesses_out():
    finding = {
        "markdown": "Analysis that names ad as a suspect.",
        "impact": "Checkout fails",
        "ruled_out": ["ad"],
        "causes": [
            {"component": {"kind": "service", "name": "cart", "namespace": "shop"}, "mechanism": "selector matches no pod", "trigger": {"key": "selector", "value": "app=carts"}, "affected": [{"name": "frontend", "kind": "deployment", "namespace": "shop"}]},
            {"component": {"kind": "deployment", "name": "checkout", "namespace": "shop"}, "knock_on_of": 0, "affected": ["shop/Deployment/frontend"]},
            {"component": "ad", "mechanism": "slow", "stated": False},
            {"component": "email", "knock_on_of": 2},
            {"component": {"kind": "config", "name": "valkey-secret"}, "summary": "stale password.", "trigger": "rotation", "relation": "independent"},
        ],
    }
    assert sregym.diagnosis_for({"finding": finding}) == (
        "Root cause 1:\nOrigin: service cart in namespace shop.\nMechanism: selector matches no pod.\nChanged value: selector set to app=carts.\n"
        "Affected: deployment frontend in namespace shop, deployment checkout in namespace shop, Deployment frontend in namespace shop.\n\n"
        "Root cause 2:\nOrigin: config valkey-secret.\nMechanism: stale password.\nChanged value: rotation.\n\nImpact: Checkout fails."
    )


@pytest.mark.parametrize(
    ("finding", "text"),
    [
        (None, sregym.NO_DIAGNOSIS),
        ({"no_incident": True, "markdown": "fine"}, sregym.NO_FAULT),
        ({"markdown": "x", "root_cause": {"component": "shop/Deployment/cart", "summary": "crashes", "trigger": {"key": "image"}}}, "Origin: Deployment cart in namespace shop.\nMechanism: crashes.\nChanged value: image."),
        ({"markdown": " The text. ", "causes": [{"component": "x", "stated": False}]}, "The text."),
        ({"markdown": "", "causes": [{"mechanism": " "}]}, sregym.NO_DIAGNOSIS),
    ],
)
def test_without_a_stated_cause_the_diagnosis_falls_back_to_the_root_cause_the_text_or_a_miss(finding, text):
    assert sregym.render_diagnosis(finding) == text


def test_the_kubectl_tool_is_usable_only_when_it_is_approved_and_marked_read_only():
    listed = lambda **tool: sregym.kubectl_tool_state([{"name": "rollback_command", "state": "offered"}, {"name": "exec_kubectl_cmd_safely", **tool}])
    assert listed(state="approved", read_only=True).usable
    assert not listed(state="approved", read_only=False).usable and not listed(state="offered", read_only=True).usable
    assert sregym.kubectl_tool_state([]).reason() == "exec_kubectl_cmd_safely is missing"
    assert listed(state="refused", refusal="destructive").reason() == "exec_kubectl_cmd_safely is refused (destructive)"


def test_the_registry_runs_this_adapter_on_the_host_without_container_isolation(tmp_path: Path):
    text = sregym.registry_yaml(tmp_path, ["--server-image", "img:rca", "--ledger-path", "/a b/spend.jsonl"])
    command = f"uv run --locked --project {tmp_path} python -m observebase_bench.sregym run --server-image img:rca --ledger-path '/a b/spend.jsonl'"
    assert text.splitlines() == ["agents:", "  - name: observebase", f"    kickoff_command: {json.dumps(command)}", f'    kickoff_workdir: "{tmp_path}"', "    kickoff_env: null", "    install_script: null", "    agent_version: null", "    container_isolation: false"]


@pytest.mark.parametrize(("wall", "remaining", "deadline"), [(1500, None, 1500), (1500, 1000, 640), (1500, 3000, 1500), (1500, 100, 0)])
def test_the_run_deadline_keeps_time_for_the_submission(wall, remaining, deadline):
    assert sregym.deadline_sec(wall, remaining) == deadline


def test_port_forwards_listen_on_loopback_and_on_linux_the_docker_bridge(monkeypatch):
    assert sregym.forward_addresses("darwin") == ("127.0.0.1",)
    monkeypatch.setattr(subprocess, "run", lambda *a, **k: SimpleNamespace(returncode=0, stdout="172.17.0.1\n", stderr=""))
    assert sregym.forward_addresses("linux") == ("127.0.0.1", "172.17.0.1")
    assert sregym.port_forward_args("loki", 40000, 3100, ("127.0.0.1", "172.17.0.1")) == [
        "kubectl", "port-forward", "-n", "observe", "svc/loki", "40000:3100", "--address", "127.0.0.1,172.17.0.1",
    ]
    monkeypatch.setattr(subprocess, "run", lambda *a, **k: SimpleNamespace(returncode=1, stdout="", stderr="no bridge"))
    with pytest.raises(sregym.UnsupportedProblem, match="gave no gateway address: no bridge"):
        sregym.docker_bridge_gateway()


class Process:
    def __init__(self, exited: bool = False):
        self.exited = exited
        self.ended: list[str] = []

    def poll(self):
        return 1 if self.exited else None

    def kill(self):
        self.ended.append("kill")

    def wait(self):
        self.ended.append("wait")


@pytest.fixture
def kubectl(monkeypatch):
    def start(process: Process, listening: bool) -> None:
        monkeypatch.setattr(sregym, "forward_addresses", lambda: ("127.0.0.1",))
        monkeypatch.setattr(sregym, "_listening", lambda port: listening)
        monkeypatch.setattr(subprocess, "Popen", lambda args, **kwargs: process)

    return start


def test_a_forwarded_port_is_open_until_the_block_ends(monkeypatch, kubectl):
    process = Process()
    kubectl(process, listening=True)
    monkeypatch.setattr(sregym, "free_port", lambda: 40080)
    with sregym.forwarded_port("prometheus-server", 80) as port:
        assert port == 40080 and process.ended == []
    assert process.ended == ["kill", "wait"]


@pytest.mark.parametrize(("exited", "error"), [(True, "observe/loki exited"), (False, "did not listen within 0 seconds")])
def test_a_port_that_never_opens_is_an_error_and_leaves_no_kubectl_behind(kubectl, exited, error):
    process = Process(exited)
    kubectl(process, listening=False)
    with pytest.raises(sregym.UnsupportedProblem, match=error), sregym.forwarded_port("loki", 3100, timeout_sec=0):
        pass
    assert process.ended == ["kill", "wait"]


class Conductor:
    def __init__(self, stages=("diagnosis",), status_stages=("diagnosis",), submit_error: bool = False):
        self.stages, self.status_stages, self.submit_error = stages, list(status_stages), submit_error
        self.submitted: list[str] = []

    def app(self) -> sregym.App:
        return sregym.App("astronomy-shop", "astronomy", ("astronomy",), "An online shop.", tuple(self.stages))

    def status(self) -> sregym.Status:
        return sregym.Status(self.status_stages.pop(0) if len(self.status_stages) > 1 else self.status_stages[0], 2000)

    def submit_diagnosis(self, solution: str) -> Any:
        self.submitted.append(solution)
        if self.submit_error:
            raise sregym.ConductorError("POST /submit failed: refused")
        return {"accepted": True}


class Server:
    def __init__(self, tools: list[dict[str, Any]], run: dict[str, Any]):
        self.tools, self.run = tools, run
        self.started: list[dict[str, Any]] = []

    def mcp_tools(self, uid: str) -> list[dict[str, Any]]:
        if isinstance(self.tools, Exception):
            raise self.tools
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

    def __init__(self, config, datasources, logs_dir, llm_key, extra_files):
        self.config, self.datasources, self.llm_key, self.extra_files = config, datasources, llm_key, extra_files
        self.base_url, self.key, self.stopped = "http://127.0.0.1:1", "obk", False
        self.fixtures = sorted(path.name for path in config.replay_dir.iterdir()) if config.replay_dir else []
        Stack.made.append(self)

    async def start(self) -> None:
        pass

    def stop(self) -> None:
        self.stopped = True


@contextmanager
def forwarded_port(service: str, remote_port: int):
    yield remote_port + 40000


APPROVED = [{"name": "exec_kubectl_cmd_safely", "state": "approved", "read_only": True}]
FINDING = {"state": "succeeded", "usage": {"cost_usd": 0.25}, "finding": {"markdown": "x", "causes": [{"component": "Service/cart", "mechanism": "no endpoints"}]}}


@pytest.fixture
def runner(monkeypatch, tmp_path: Path):
    Stack.made = []
    docker: list[list[str]] = []
    pulled: list[str] = []
    monkeypatch.setattr(sregym, "Stack", Stack)
    monkeypatch.setattr(sregym, "forwarded_port", forwarded_port)
    monkeypatch.setattr(sregym, "ensure_image", pulled.append)
    monkeypatch.setattr(sregym, "time", SimpleNamespace(monotonic=itertools.count(0, 5).__next__, sleep=lambda _: None))
    monkeypatch.setattr(subprocess, "run", lambda args, **kwargs: docker.append(args) or SimpleNamespace(returncode=0, stdout="", stderr=""))
    monkeypatch.setattr(adapter, "wait_for_terminal", functools.partial(api.wait_for_terminal, clock=itertools.count(0, 1000).__next__, sleep=lambda _: None))

    def make(server: Server, conductor: Conductor, **options: Any) -> sregym.Runner:
        monkeypatch.setattr(sregym, "Client", lambda base_url, key: server)
        values = {"model": "replay/replay", "conductor_url": "http://c", "mcp_url": "http://host.docker.internal:9954/kubectl/sse", "out": str(tmp_path / "run_1"), **options}
        return sregym.Runner(sregym.Options(**values), conductor, {"SREGYM_ARTIFACT_ID": "artifact-7"})

    make.docker, make.pulled = docker, pulled
    return make


def test_a_run_forwards_the_stores_investigates_with_kubectl_and_submits_the_diagnosis_once(runner, tmp_path: Path):
    server, conductor = Server(APPROVED, dict(FINDING)), Conductor(status_stages=("setup", "diagnosis"))
    ledger = tmp_path / "spend.jsonl"
    assert runner(server, conductor, spend_cap_usd=5, ledger_path=str(ledger), code_mode=True).run() == 0
    out = tmp_path / "run_1"
    stack = Stack.made[0]
    assert server.started == [{"kind": "investigate", "prompt": sregym.question(conductor.app())}]
    assert conductor.submitted == ["Origin: Service cart.\nMechanism: no endpoints."]
    assert (out / "diagnosis.txt").read_text() == "Origin: Service cart.\nMechanism: no endpoints.\n"
    assert json.loads((out / "submission.json").read_text()) == {"stage": "diagnosis", "response": {"accepted": True}}
    assert json.loads((out / "trajectory.json").read_text())["agent"]["model_name"] == "replay/replay"
    assert stack.fixtures == ["sregym-kubectl.json", "sregym-telemetry.json"] and stack.stopped
    assert stack.config.add_hosts == ("host.docker.internal:host-gateway",) and stack.config.code_mode is True
    assert 'url: "http://host.docker.internal:40080"' in stack.datasources and 'url: "http://host.docker.internal:43100"' in stack.datasources
    assert stack.extra_files["mcp-sources.yaml"] == sregym.mcp_sources_yaml("http://host.docker.internal:9954/kubectl/sse")
    network = runner.docker[0][-1]
    assert runner.docker == [["docker", "network", "create", "--label", "observebase-bench", network], ["docker", "network", "rm", network]]
    notes = (out / "notes.txt").read_text().splitlines()
    assert notes[0].startswith("traces: not read") and notes[4].startswith("code mode: true")
    assert "model: the replay model, with a fixture written for this problem's question" in notes
    assert "prometheus-server: read through kubectl port-forward on host port 40080" in notes
    assert notes[-1].startswith("kubectl: exec_kubectl_cmd_safely approved on the MCP source sregym-kubectl")
    assert [json.loads(line)["trial"] for line in ledger.read_text().splitlines()] == ["artifact-7"]


def test_a_telemetry_only_baseline_runs_without_kubectl_and_notes_a_cancelled_run(runner, tmp_path: Path):
    server = Server(api.ApiError(404, "no source"), {"state": "running"})
    conductor = Conductor()
    assert runner(server, conductor, without_kubectl=True, kubectl_wait_sec=10, prometheus_url="http://p", loki_url="http://l", replay_dir=str(tmp_path)).run() == 0
    assert sregym.NO_KUBECTL_STEP in server.started[0]["prompt"]
    notes = (tmp_path / "run_1" / "notes.txt").read_text()
    assert "kubectl: not available, exec_kubectl_cmd_safely is unavailable (HTTP 404: no source)" in notes
    assert "run: cancelled after" in notes and "port-forward" not in notes
    assert conductor.submitted == [sregym.NO_DIAGNOSIS]


@pytest.mark.parametrize(
    ("conductor", "tools", "message"),
    [
        (Conductor(stages=("mitigation",)), APPROVED, "has no diagnosis stage"),
        (Conductor(status_stages=("mitigation",)), APPROVED, "at stage 'mitigation', not 'diagnosis'"),
        (Conductor(), [{"name": "exec_kubectl_cmd_safely", "state": "refused", "refusal": "destructive"}], "the cluster cannot be read: exec_kubectl_cmd_safely is refused"),
        (Conductor(), [{"name": "exec_kubectl_cmd_safely", "state": "approved", "read_only": False}], "is approved but not marked read-only by its server, and an investigation refuses such a tool"),
    ],
)
def test_a_run_that_cannot_investigate_submits_nothing(runner, conductor, tools, message):
    with pytest.raises(sregym.UnsupportedProblem, match=message):
        runner(Server(tools, dict(FINDING)), conductor, prometheus_url="http://p", loki_url="http://l").run()
    assert conductor.submitted == []


def test_a_failed_submission_is_recorded_and_raised(runner, tmp_path: Path):
    with pytest.raises(sregym.ConductorError):
        runner(Server(APPROVED, dict(FINDING)), Conductor(submit_error=True), prometheus_url="http://p", loki_url="http://l").run()
    assert json.loads((tmp_path / "run_1" / "submission.json").read_text()) == {"stage": "diagnosis", "error": "POST /submit failed: refused"}


def test_the_command_prints_the_subset_writes_the_registry_and_runs_with_sregym_defaults(tmp_path: Path, capsys):
    assert sregym.main(["subset"]) == 0
    assert capsys.readouterr().out.splitlines() == list(sregym.SUBSET)
    registry = tmp_path / "agents.yaml"
    assert sregym.main(["registry", "--out", str(registry), "--", "--server-image", "img"]) == 0
    assert "sregym run --server-image img" in registry.read_text()
    seen = []
    env = {"AGENT_MODEL_ID": "anthropic/claude", "AGENT_LOGS_DIR": str(tmp_path / "logs"), "API_PORT": "8100", "MCP_SERVER_PORT": "9000"}
    assert sregym.main(["run", "--investigation-loop", "false", "--code-mode", "true", "--without-kubectl"], env, lambda options, env: seen.append(options) or 3) == 3
    options = seen[0]
    assert (options.model, options.conductor_url, options.mcp_url, options.out) == ("anthropic/claude", "http://127.0.0.1:8100", "http://host.docker.internal:9000/kubectl/sse", str(tmp_path / "logs"))
    assert (options.investigation_loop, options.code_mode, options.without_kubectl, options.server_image) == (False, True, True, "observebase-server:local")


@pytest.mark.parametrize(("env", "message"), [({"AGENT_MODEL_ID": "a/b"}, "pass --out"), ({"AGENT_LOGS_DIR": "/logs"}, "pass --model")])
def test_a_run_needs_a_model_and_an_output_folder(env, message):
    with pytest.raises(ValueError, match=message):
        sregym.main(["run"], env, lambda options, env: 0)
