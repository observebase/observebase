import argparse
import asyncio
import json
import os
import re
import secrets
import shlex
import socket
import subprocess
import sys
import tempfile
import time
import urllib.error
import urllib.request
from collections.abc import Callable, Iterable, Iterator
from contextlib import ExitStack, contextmanager
from dataclasses import dataclass
from pathlib import Path
from typing import Any

from pydantic import ConfigDict, Field

from observebase_bench import adapter, atif
from observebase_bench.adapter import AGENT_NAME, AGENT_VERSION, LLM_KEY_FILE_ENV, MCP_SOURCES_FILE, RunOptions, llm_key, read_causes, record_spend, run_to_end, split_model
from observebase_bench.api import ApiError, Client
from observebase_bench.server import LABEL, POSTGRES_IMAGE, ServerConfig, Stack, ensure_image

PROMPT_LIMIT = 4000
DIAGNOSIS = "diagnosis"
WAITING_STAGES = ("setup", "tearing_down", None)

HOST_ALIAS = "host.docker.internal"
OBSERVE_NAMESPACE = "observe"
PROMETHEUS_SERVICE = ("prometheus-server", 80)
LOKI_SERVICE = ("loki", 3100)
DEFAULT_MCP_PORT = 9954
KUBECTL_PATH = "/kubectl/sse"
KUBECTL_SOURCE = "sregym-kubectl"
KUBECTL_TOOL = "exec_kubectl_cmd_safely"

SUBMIT_TIMEOUT_SEC = 330
SUBMIT_MARGIN_SEC = 360
STAGE_WAIT_SEC = 120
REPLAY_TEMPLATE = Path(__file__).resolve().parent.parent / "fixtures" / "sregym-answer.json"
NO_DIAGNOSIS = "The investigation produced no diagnosis."
NO_FAULT = "The investigation found no faulty component."

SUBSET: tuple[str, ...] = (
    "edge_request_filter_cpu_saturation",
    "kafka_poison_pill_hol_block",
    "valkey_auth_disruption",
    "secret_rotation_stale_env_credentials_astronomy_shop",
    "search_rate_retry_collapse_hotel_reservation",
    "env_variable_shadowing_astronomy_shop",
    "internal_traffic_policy_local_astronomy_shop",
    "network_policy_block",
    "service_dns_resolution_failure_social_network",
    "service_wrong_pod_selection_hotel_reservation",
)

COMPONENT = re.compile(
    r"^\s*(?:(?P<namespace>[a-z0-9][a-z0-9-]*)/)?(?P<kind>[A-Z][A-Za-z]+)/(?P<name>[A-Za-z0-9][A-Za-z0-9._-]*)\s*$"
)

TELEMETRY_STEP = "Start from the telemetry: the datasource `prometheus` holds metrics and `loki` holds logs. There is no trace datasource. Find the symptom first: failed or slow requests, error logs, queue lag."
KUBECTL_STEPS = (
    "Read the cluster through the MCP source `sregym-kubectl` and its tool `exec_kubectl_cmd_safely`. Every command starts with `kubectl` and only reads: get, describe, logs, top and get events. Never run apply, create, delete, edit, patch, replace, scale, rollout, set, label, annotate, exec, cp or any other command that changes the cluster.",
    "When telemetry shows only a symptom, look in the cluster for the change behind it: pods not Ready, restarts, recent events, Service selectors against pod labels and endpoints, internalTrafficPolicy, NetworkPolicies, ResourceQuotas and LimitRanges, admission webhooks, HPAs, and the env vars, Secrets, ConfigMaps and resource limits of running pods that differ from their workload spec.",
)
NO_KUBECTL_STEP = "The cluster's Kubernetes objects cannot be read in this run, so work from telemetry alone."
ORIGIN_STEP = "Follow the failing path to the first component whose own configuration or state is wrong, and check that configuration before you conclude. A component that only suffers from another one is not the origin."
ANSWER_STEPS = (
    "Fill causes with one entry per origin. Its component has the kind (deployment, service, pod, config or other), the name exactly as the cluster spells it, written Kind/name for any other Kubernetes kind such as NetworkPolicy/deny-all, and the namespace. Its mechanism says what is wrong with the concrete value, and its trigger names the key that changed (the selector, port, policy, env var, limit or secret) with its wrong value.",
    "List a component that only suffers from an origin under that cause's affected, or as a cause with knock_on_of set to the origin's index, never as an origin. Set impact to the affected components by name. Name no other component as a cause; put what you checked and excluded under ruled_out only.",
)


def playbook(kubectl: bool = True) -> str:
    steps = (TELEMETRY_STEP, *(KUBECTL_STEPS if kubectl else (NO_KUBECTL_STEP,)), ORIGIN_STEP)
    work = "\n".join(f"- {step}" for step in steps)
    answer = "\n".join(f"- {step}" for step in ANSWER_STEPS)
    return f"How to work:\n{work}\n\nHow to answer:\n{answer}"


class UnsupportedProblem(Exception):
    pass


class ConductorError(Exception):
    pass


@dataclass(frozen=True)
class App:
    name: str
    namespace: str
    namespaces: tuple[str, ...]
    description: str
    stages: tuple[str, ...]

    @classmethod
    def from_get_app(cls, data: Any) -> "App":
        if not isinstance(data, dict):
            raise ConductorError(f"GET /get_app answered {type(data).__name__}, not an object")
        name, namespace = data.get("app_name"), data.get("namespace")
        if not isinstance(name, str) or not name.strip() or not isinstance(namespace, str) or not namespace.strip():
            raise ConductorError("GET /get_app gave no app_name or namespace")
        listed = [item for item in data.get("namespaces") or () if isinstance(item, str) and item.strip()]
        namespaces = tuple(dict.fromkeys([namespace.strip(), *(item.strip() for item in listed)]))
        description = data.get("descriptions", data.get("description"))
        stages = tuple(str(stage) for stage in data.get("stages") or ())
        return cls(name.strip(), namespace.strip(), namespaces, "" if description is None else str(description).strip(), stages)


@dataclass(frozen=True)
class Status:
    stage: str | None
    remaining_sec: float | None

    @classmethod
    def from_status(cls, data: Any) -> "Status":
        if not isinstance(data, dict):
            raise ConductorError(f"GET /status answered {type(data).__name__}, not an object")
        remaining = data.get("agent_remaining_seconds")
        return cls(data.get("stage"), float(remaining) if isinstance(remaining, int | float) else None)


def conductor_url(env: dict[str, str]) -> str:
    host = env.get("API_HOSTNAME") or "127.0.0.1"
    if host in ("0.0.0.0", "::"):
        host = "127.0.0.1"
    return f"http://{host}:{env.get('API_PORT') or '8000'}"


def mcp_url(env: dict[str, str], host: str = HOST_ALIAS) -> str:
    return f"http://{host}:{env.get('MCP_SERVER_PORT') or DEFAULT_MCP_PORT}{KUBECTL_PATH}"


def host_of(url: str) -> str:
    return url.split("://", 1)[-1].split("/", 1)[0].rsplit(":", 1)[0]


def submit_body(solution: str) -> dict[str, str]:
    return {"solution": solution, "stage": DIAGNOSIS}


class Conductor:
    def __init__(self, base_url: str):
        self.base_url = base_url.rstrip("/")

    def _call(self, method: str, path: str, body: dict[str, Any] | None = None, timeout: float = 30) -> Any:
        data = None if body is None else json.dumps(body).encode()
        request = urllib.request.Request(f"{self.base_url}{path}", data=data, method=method)
        if data is not None:
            request.add_header("Content-Type", "application/json")
        try:
            with urllib.request.urlopen(request, timeout=timeout) as response:
                return json.loads(response.read() or b"{}")
        except urllib.error.HTTPError as error:
            raise ConductorError(f"{method} {path} answered {error.code}: {error.read().decode(errors='replace')[:500]}") from None
        except (urllib.error.URLError, OSError) as error:
            raise ConductorError(f"{method} {path} failed: {error}") from None

    def app(self) -> App:
        return App.from_get_app(self._call("GET", "/get_app"))

    def status(self) -> Status:
        return Status.from_status(self._call("GET", "/status"))

    def submit_diagnosis(self, solution: str) -> Any:
        return self._call("POST", "/submit", submit_body(solution), timeout=SUBMIT_TIMEOUT_SEC)


def datasources_yaml(prometheus: str, loki: str) -> str:
    lines = ["datasources:"]
    for uid, name, url in (("prometheus", "Prometheus", prometheus), ("loki", "Loki", loki)):
        lines += [f"  - uid: {uid}", f"    type: {uid}", f"    name: {name}", f"    {uid}:", f"      url: {json.dumps(url)}"]
    return "\n".join(lines) + "\n"


def mcp_sources_yaml(url: str) -> str:
    description = "Read the benchmark cluster's Kubernetes objects, events and pod logs with kubectl."
    return adapter.mcp_sources_yaml(KUBECTL_SOURCE, "SREGym kubectl", description, url, [KUBECTL_TOOL])


def server_settings(source_url: str) -> tuple[tuple[str, str], ...]:
    return adapter.mcp_source_settings(host_of(source_url))


def _clip(text: str, room: int) -> str:
    if len(text) <= room:
        return text
    return text[: max(room - 1, 0)].rstrip() + "…"


def question(app: App, kubectl: bool = True, limit: int = PROMPT_LIMIT) -> str:
    where = "namespace " + app.namespaces[0] if len(app.namespaces) == 1 else "namespaces " + ", ".join(app.namespaces)
    head = f"Users of the application {app.name}, which runs on Kubernetes in {where}, see it misbehave. Find the root cause."
    tail = "\n\n" + playbook(kubectl)
    if not app.description:
        text = head + tail
    else:
        label = "\n\nAbout the application: "
        room = limit - len(head) - len(label) - len(tail)
        if room < 40:
            raise UnsupportedProblem(f"the app name and namespaces leave no room for the question within {limit} characters")
        text = head + label + _clip(app.description, room) + tail
    if len(text) > limit:
        raise UnsupportedProblem(f"the question is {len(text)} characters, over the server's {limit}")
    return text


def replay_fixtures(template: dict[str, Any], app: App) -> dict[str, dict[str, Any]]:
    return {
        f"sregym-{'kubectl' if kubectl else 'telemetry'}.json": {**template, "prompt": question(app, kubectl)}
        for kubectl in (True, False)
    }


def start_body(question_text: str) -> dict[str, Any]:
    return {"kind": "investigate", "prompt": question_text}


def component_text(value: Any) -> str | None:
    if isinstance(value, dict):
        kind, name, namespace = (str(value.get(key) or "").strip() for key in ("kind", "name", "namespace"))
        if not name:
            return None
        if (found := COMPONENT.match(name)) is not None:
            kind, name, namespace = found["kind"], found["name"], namespace or found["namespace"] or ""
        text = f"{kind} {name}" if kind and kind != "other" else name
        return f"{text} in namespace {namespace}" if namespace else text
    if not isinstance(value, str) or not value.strip():
        return None
    found = COMPONENT.match(value)
    if found is None:
        return value.strip()
    text = f"{found['kind']} {found['name']}"
    return f"{text} in namespace {found['namespace']}" if found["namespace"] else text


def _trigger_text(value: Any) -> str | None:
    if isinstance(value, dict):
        key, item = (str(value.get(name) or "").strip() for name in ("key", "value"))
        if not key:
            return None
        return f"{key} set to {item}" if item else key
    if isinstance(value, str) and value.strip():
        return value.strip()
    return None


def _sentence(text: str) -> str:
    text = text.strip()
    return text if text.endswith((".", "!", "?")) else text + "."


@dataclass(frozen=True)
class Cause:
    origin: str | None
    mechanism: str | None
    trigger: str | None
    affected: tuple[str, ...]

    @classmethod
    def from_entry(cls, entry: dict[str, Any], followers: Iterable[dict[str, Any]] = ()) -> "Cause":
        origin = component_text(entry.get("component"))
        scope = [*(entry.get("affected") or ()), *(part for follower in followers for part in (follower.get("component"), *(follower.get("affected") or ())))]
        affected = [text for text in dict.fromkeys(component_text(item) for item in scope if item) if text and text != origin]
        mechanism = entry.get("mechanism") or entry.get("summary")
        return cls(
            origin=origin,
            mechanism=mechanism.strip() if isinstance(mechanism, str) and mechanism.strip() else None,
            trigger=_trigger_text(entry.get("trigger")),
            affected=tuple(affected),
        )

    def lines(self) -> list[str]:
        lines = []
        if self.origin:
            lines.append(f"Origin: {_sentence(self.origin)}")
        if self.mechanism:
            lines.append(f"Mechanism: {_sentence(self.mechanism)}")
        if self.trigger:
            lines.append(f"Changed value: {_sentence(self.trigger)}")
        if self.affected:
            lines.append(f"Affected: {_sentence(', '.join(self.affected))}")
        return lines


def _from_causes(entries: list[Any]) -> list[Cause]:
    found = read_causes(entries)
    followers: dict[int, list[dict[str, Any]]] = {index: [] for index, _ in found.roots}
    for _, entry, parent in found.knock_ons:
        followers[parent].append(entry)
    return [Cause.from_entry(entry, followers[index]) for index, entry in found.roots]


def stated_causes(finding: dict[str, Any]) -> list[Cause]:
    entries = finding.get("causes")
    if isinstance(entries, list) and entries:
        causes = _from_causes(entries)
    elif isinstance(finding.get("root_cause"), dict):
        causes = [Cause.from_entry(finding["root_cause"])]
    else:
        causes = []
    return [cause for cause in causes if cause.origin or cause.mechanism]


def render_diagnosis(finding: dict[str, Any] | None) -> str:
    if not finding:
        return NO_DIAGNOSIS
    if finding.get("no_incident"):
        return NO_FAULT
    causes = stated_causes(finding)
    if not causes:
        return (finding.get("markdown") or "").strip() or NO_DIAGNOSIS
    blocks = []
    for number, cause in enumerate(causes, 1):
        lines = cause.lines()
        if len(causes) > 1:
            lines = [f"Root cause {number}:", *lines]
        blocks.append("\n".join(lines))
    impact = finding.get("impact")
    if isinstance(impact, str) and impact.strip():
        blocks.append(f"Impact: {_sentence(impact)}")
    return "\n\n".join(blocks)


def diagnosis_for(request: dict[str, Any]) -> str:
    return render_diagnosis(request.get("finding"))


@dataclass(frozen=True)
class KubectlTool:
    state: str
    refusal: str | None = None
    read_only: bool = False

    @property
    def usable(self) -> bool:
        return self.state == "approved" and self.read_only

    def note(self) -> str:
        return f"kubectl: {KUBECTL_TOOL} approved on the MCP source {KUBECTL_SOURCE}, marked read-only by its server"

    def reason(self) -> str:
        if self.state == "approved":
            return f"{KUBECTL_TOOL} is approved but not marked read-only by its server, and an investigation refuses such a tool"
        return f"{KUBECTL_TOOL} is {self.state}" + (f" ({self.refusal})" if self.refusal else "")


def kubectl_tool_state(tools: Iterable[dict[str, Any]]) -> KubectlTool:
    for tool in tools:
        if tool.get("name") == KUBECTL_TOOL:
            return KubectlTool(str(tool.get("state")), tool.get("refusal"), tool.get("read_only") is True)
    return KubectlTool("missing")


class Options(RunOptions):
    model_config = ConfigDict(extra="forbid")

    model: str
    server_image: str = "observebase-server:local"
    wall_timeout_sec: int = Field(default=1500, ge=60)
    conductor_url: str
    mcp_url: str
    prometheus_url: str | None = None
    loki_url: str | None = None
    kubectl_wait_sec: int = Field(default=120, ge=10)
    without_kubectl: bool = False
    out: str


def registry_yaml(project: Path, run_args: list[str]) -> str:
    command = shlex.join(["uv", "run", "--locked", "--project", str(project), "python", "-m", "observebase_bench.sregym", "run", *run_args])
    return "\n".join(
        [
            "agents:",
            f"  - name: {AGENT_NAME}",
            f"    kickoff_command: {json.dumps(command)}",
            f"    kickoff_workdir: {json.dumps(str(project))}",
            "    kickoff_env: null",
            "    install_script: null",
            "    agent_version: null",
            "    container_isolation: false",
            "",
        ]
    )


def deadline_sec(wall_timeout_sec: float, remaining_sec: float | None, margin_sec: float = SUBMIT_MARGIN_SEC) -> float:
    if remaining_sec is None:
        return wall_timeout_sec
    return max(min(wall_timeout_sec, remaining_sec - margin_sec), 0)


def free_port() -> int:
    with socket.create_server((LOOPBACK, 0)) as unused:
        return unused.getsockname()[1]


LOOPBACK = "127.0.0.1"


def docker_bridge_gateway() -> str:
    done = subprocess.run(
        ["docker", "network", "inspect", "bridge", "--format", "{{(index .IPAM.Config 0).Gateway}}"],
        capture_output=True,
        text=True,
        check=False,
    )
    gateway = done.stdout.strip()
    if done.returncode != 0 or not gateway:
        raise UnsupportedProblem(f"docker network inspect bridge gave no gateway address: {done.stderr.strip()}")
    return gateway


def forward_addresses(platform: str = sys.platform) -> tuple[str, ...]:
    if platform.startswith("linux"):
        return (LOOPBACK, docker_bridge_gateway())
    return (LOOPBACK,)


def port_forward_args(service: str, local_port: int, remote_port: int, addresses: tuple[str, ...]) -> list[str]:
    return [
        "kubectl",
        "port-forward",
        "-n",
        OBSERVE_NAMESPACE,
        f"svc/{service}",
        f"{local_port}:{remote_port}",
        "--address",
        ",".join(addresses),
    ]


def _listening(port: int) -> bool:
    with socket.socket() as client:
        return client.connect_ex((LOOPBACK, port)) == 0


@contextmanager
def forwarded_port(service: str, remote_port: int, timeout_sec: float = 30) -> Iterator[int]:
    port = free_port()
    args = port_forward_args(service, port, remote_port, forward_addresses())
    kubectl = subprocess.Popen(args, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    give_up = time.monotonic() + timeout_sec
    try:
        while not _listening(port):
            if kubectl.poll() is not None:
                raise UnsupportedProblem(f"kubectl port-forward to {OBSERVE_NAMESPACE}/{service} exited")
            if time.monotonic() >= give_up:
                raise UnsupportedProblem(f"kubectl port-forward to {OBSERVE_NAMESPACE}/{service} did not listen within {timeout_sec:.0f} seconds")
            time.sleep(0.5)
        yield port
    finally:
        kubectl.kill()
        kubectl.wait()


def _docker(*args: str) -> None:
    done = subprocess.run(["docker", *args], capture_output=True, text=True, check=False)
    if done.returncode != 0:
        raise UnsupportedProblem(f"docker {args[0]} {args[1] if len(args) > 1 else ''} failed: {done.stderr.strip()}")


def _write_json(path: Path, value: Any) -> None:
    path.write_text(json.dumps(value, indent=2) + "\n", encoding="utf-8")


class Runner:
    def __init__(self, options: Options, conductor: Conductor, env: dict[str, str]):
        self.options = options
        self.conductor = conductor
        self.env = env
        self.out = Path(options.out)
        self.notes: list[str] = []
        self.ledger = options.spend_ledger()

    def _llm_key(self, provider: str) -> str | None:
        return llm_key(provider, self.env.get(LLM_KEY_FILE_ENV))

    def _note(self, line: str) -> None:
        self.notes.append(line)
        self.out.mkdir(parents=True, exist_ok=True)
        (self.out / "notes.txt").write_text("".join(f"{note}\n" for note in self.notes), encoding="utf-8")

    def wait_for_diagnosis_stage(self) -> Status:
        deadline = time.monotonic() + STAGE_WAIT_SEC
        while True:
            status = self.conductor.status()
            if status.stage == DIAGNOSIS:
                return status
            if status.stage not in WAITING_STAGES or time.monotonic() >= deadline:
                raise UnsupportedProblem(f"the conductor is at stage {status.stage!r}, not {DIAGNOSIS!r}")
            time.sleep(2)

    def run(self) -> int:
        started = time.monotonic()
        provider, model = split_model(self.options.model, "--model")
        if self.ledger is not None:
            self.ledger.ensure_room()
        app = self.conductor.app()
        if DIAGNOSIS not in app.stages:
            raise UnsupportedProblem(f"this problem has no {DIAGNOSIS} stage (stages: {', '.join(app.stages) or 'none'})")
        status = self.wait_for_diagnosis_stage()
        for image in (self.options.server_image, POSTGRES_IMAGE):
            ensure_image(image)
        self._note("traces: not read, because SREGym's Jaeger is 1.57 and the Jaeger datasource needs 2.21 or later")
        self._note("mitigation: not submitted; this adapter answers the diagnosis stage only")
        self._note(self.options.grounding_note())
        self._note(self.options.loop_note())
        self._note(self.options.code_mode_note())
        forwards = ExitStack()
        network = f"observebase-sregym-{secrets.token_hex(4)}"
        stack = None
        fixtures = tempfile.TemporaryDirectory(prefix="observebase-sregym-replay-")
        try:
            replay_dir = self.options.replay_dir
            if provider == "replay" and replay_dir is None:
                replay_dir = self._write_replay_fixtures(app, Path(fixtures.name))
            prometheus = self.options.prometheus_url or self._forward(forwards, *PROMETHEUS_SERVICE)
            loki = self.options.loki_url or self._forward(forwards, *LOKI_SERVICE)
            _docker("network", "create", "--label", LABEL, network)
            config = ServerConfig(
                image=self.options.server_image,
                network=network,
                llm_provider=provider,
                llm_model=model,
                llm_effort=self.options.llm_effort,
                **self.options.server_settings(),
                run_max_cost_usd=self.options.run_max_cost_usd,
                replay_dir=Path(replay_dir) if replay_dir else None,
                add_hosts=(f"{HOST_ALIAS}:host-gateway",),
                extra_env=server_settings(self.options.mcp_url),
            )
            files = {MCP_SOURCES_FILE: mcp_sources_yaml(self.options.mcp_url)}
            stack = Stack(config, datasources_yaml(prometheus, loki), self.out, self._llm_key(provider), files)
            asyncio.run(stack.start())
            client = Client(stack.base_url, stack.key)
            kubectl = self._kubectl_ready(client)
            text = question(app, kubectl)
            elapsed = time.monotonic() - started
            remaining = None if status.remaining_sec is None else status.remaining_sec - elapsed
            budget = deadline_sec(self.options.wall_timeout_sec - elapsed, remaining)
            request = self._investigate(client, text, budget)
        finally:
            if stack is not None:
                stack.stop()
            subprocess.run(["docker", "network", "rm", network], capture_output=True, check=False)
            forwards.close()
            fixtures.cleanup()
        return self._submit(request)

    def _write_replay_fixtures(self, app: App, directory: Path) -> str:
        directory.chmod(0o755)
        template = json.loads(REPLAY_TEMPLATE.read_text(encoding="utf-8"))
        for name, fixture in replay_fixtures(template, app).items():
            path = directory / name
            _write_json(path, fixture)
            path.chmod(0o644)
        self._note("model: the replay model, with a fixture written for this problem's question")
        return str(directory)

    def _forward(self, forwards: ExitStack, service: str, remote_port: int) -> str:
        port = forwards.enter_context(forwarded_port(service, remote_port))
        self._note(f"{service}: read through kubectl port-forward on host port {port}")
        return f"http://{HOST_ALIAS}:{port}"

    def _kubectl_ready(self, client: Client) -> bool:
        deadline = time.monotonic() + self.options.kubectl_wait_sec
        tool = KubectlTool("missing")
        while time.monotonic() < deadline:
            try:
                tool = kubectl_tool_state(client.mcp_tools(KUBECTL_SOURCE))
            except ApiError as error:
                tool = KubectlTool("unavailable", str(error))
            if tool.state in ("approved", "refused"):
                break
            time.sleep(2)
        if tool.usable:
            self._note(tool.note())
            return True
        if not self.options.without_kubectl:
            raise UnsupportedProblem(f"the cluster cannot be read: {tool.reason()}; pass --without-kubectl to diagnose from telemetry alone")
        self._note(f"kubectl: not available, {tool.reason()}; the run used telemetry alone")
        return False

    def _investigate(self, client: Client, text: str, budget_sec: float) -> dict:
        trial = self.env.get("SREGYM_ARTIFACT_ID") or self.out.name
        request, timeout = run_to_end(client, start_body(text), budget_sec, lambda seen: record_spend(self.ledger, trial, seen))
        if timeout is not None:
            self._note(f"run: cancelled after {budget_sec:.0f} seconds")
        self._save(request, text)
        return request

    def _save(self, request: dict, text: str) -> None:
        self.out.mkdir(parents=True, exist_ok=True)
        _write_json(self.out / "run.json", request)
        trajectory = atif.build_trajectory(request, text, agent_name=AGENT_NAME, agent_version=AGENT_VERSION, model_name=self.options.model)
        _write_json(self.out / "trajectory.json", trajectory)

    def _submit(self, request: dict) -> int:
        diagnosis = diagnosis_for(request)
        (self.out / "diagnosis.txt").write_text(diagnosis + "\n", encoding="utf-8")
        try:
            answer = self.conductor.submit_diagnosis(diagnosis)
        except ConductorError as error:
            _write_json(self.out / "submission.json", {"stage": DIAGNOSIS, "error": str(error)})
            raise
        _write_json(self.out / "submission.json", {"stage": DIAGNOSIS, "response": answer})
        return 0


def _parser() -> argparse.ArgumentParser:
    parser = argparse.ArgumentParser(prog="python -m observebase_bench.sregym")
    commands = parser.add_subparsers(dest="command", required=True)
    commands.add_parser("subset", help="print the ten SREGym-Lite problem ids of the fixed subset, one per line")
    registry = commands.add_parser("registry", help="write an agent registry for SREGYM_AGENT_REGISTRY that runs this adapter")
    registry.add_argument("--out", type=Path, required=True)
    registry.add_argument("run_args", nargs=argparse.REMAINDER, help="options for `run`, after --")
    run = commands.add_parser("run", help="diagnose the problem the SREGym conductor is serving and submit the diagnosis")
    run.add_argument("--model", help="<provider>/<model>; defaults to SREGym's AGENT_MODEL_ID")
    run.add_argument("--server-image")
    run.add_argument("--replay-dir")
    run.add_argument("--llm-effort")
    run.add_argument("--investigation-calls", type=int)
    run.add_argument("--investigation-loop", choices=("true", "false"))
    run.add_argument("--investigation-calls-max", type=int)
    run.add_argument("--finding-grounding", choices=("off", "enforce"))
    run.add_argument("--investigation-brief", choices=("on", "off"))
    run.add_argument("--code-mode", choices=("true", "false"))
    run.add_argument("--run-max-cost-usd", type=float)
    run.add_argument("--spend-cap-usd", type=float)
    run.add_argument("--ledger-path")
    run.add_argument("--wall-timeout-sec", type=int)
    run.add_argument("--conductor-url", help="defaults to http://API_HOSTNAME:API_PORT, as SREGym sets them")
    run.add_argument("--mcp-url", help=f"the kubectl MCP server as the server container sees it; defaults to http://{HOST_ALIAS}:MCP_SERVER_PORT{KUBECTL_PATH}")
    run.add_argument("--prometheus-url", help="skip the port-forward and reach Prometheus here")
    run.add_argument("--loki-url", help="skip the port-forward and reach Loki here")
    run.add_argument("--kubectl-wait-sec", type=int)
    run.add_argument("--without-kubectl", action="store_true", help="diagnose from telemetry alone when the run cannot use the kubectl tool")
    run.add_argument("--out", help="defaults to SREGym's AGENT_LOGS_DIR")
    return parser


def options_from(args: argparse.Namespace, env: dict[str, str]) -> Options:
    values = {
        key: value
        for key, value in vars(args).items()
        if key not in ("command", "without_kubectl") and value is not None
    }
    for flag in ("investigation_loop", "code_mode"):
        if flag in values:
            values[flag] = values[flag] == "true"
    values.setdefault("model", env.get("AGENT_MODEL_ID"))
    values.setdefault("conductor_url", conductor_url(env))
    values.setdefault("mcp_url", mcp_url(env))
    values.setdefault("out", env.get("AGENT_LOGS_DIR"))
    if not values.get("out"):
        raise ValueError("pass --out, or run under SREGym, which sets AGENT_LOGS_DIR")
    if not values.get("model"):
        raise ValueError("pass --model, or run under SREGym, which sets AGENT_MODEL_ID")
    return Options(**values, without_kubectl=args.without_kubectl)


def main(argv: list[str] | None = None, env: dict[str, str] | None = None, runner: Callable[[Options, dict[str, str]], int] | None = None) -> int:
    env = dict(os.environ if env is None else env)
    args = _parser().parse_args(argv)
    if args.command == "subset":
        print("\n".join(SUBSET))
        return 0
    if args.command == "registry":
        run_args = args.run_args[1:] if args.run_args[:1] == ["--"] else args.run_args
        args.out.write_text(registry_yaml(Path(__file__).resolve().parents[1], run_args), encoding="utf-8")
        return 0
    options = options_from(args, env)
    if runner is None:
        return Runner(options, Conductor(options.conductor_url), env).run()
    return runner(options, env)


if __name__ == "__main__":
    sys.exit(main())
