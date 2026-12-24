import asyncio
import json
import os
import secrets
import subprocess
import tempfile
import time
from collections.abc import Callable
from pathlib import Path

from harbor.agents.base import BaseAgent
from harbor.environments.base import BaseEnvironment
from harbor.models.agent.context import AgentContext

from observebase_bench import atif, orca
from observebase_bench.adapter import AGENT_NAME, AGENT_VERSION, LLM_KEY_FILE_ENV, llm_key, record_spend, run_to_end, split_model
from observebase_bench.api import ApiError, Client
from observebase_bench.ledger import SpendLedger
from observebase_bench.server import POSTGRES_IMAGE, ServerConfig, Stack, ensure_image

REPORT_STAGING = "/tmp/observebase-report.md"
CODE_READY_SEC = 60
CODE_TOOLS_WAIT_SEC = 60


class RunEndedWithoutFinding(Exception):
    pass


class ReportNotWritten(Exception):
    pass


class CodeContextUnavailable(Exception):
    pass


def image_present(image: str) -> bool:
    return subprocess.run(["docker", "image", "inspect", image], capture_output=True, check=False).returncode == 0


def make_readable(root: Path) -> None:
    for directory, dirs, files in os.walk(root):
        for name in (*dirs, *files):
            path = Path(directory) / name
            if not path.is_symlink():
                path.chmod(path.stat().st_mode | (0o555 if path.is_dir() else 0o444))
    root.chmod(root.stat().st_mode | 0o555)


class CodeServer:
    def __init__(self, image: str, network: str, code_dir: Path, logs_dir: Path):
        self.name = f"observebase-bench-code-{secrets.token_hex(4)}"
        self.image = image
        self.network = network
        self.code_dir = code_dir
        self.logs_dir = logs_dir

    def start(self, timeout_sec: float = CODE_READY_SEC) -> None:
        done = subprocess.run(
            ["docker", *orca.codeserver_args(self.name, self.network, self.code_dir, self.image)],
            capture_output=True,
            text=True,
            check=False,
        )
        if done.returncode != 0:
            raise CodeContextUnavailable(f"starting the code server {self.image} failed: {done.stderr.strip()}")
        deadline = time.monotonic() + timeout_sec
        while True:
            status = self._status()
            if status == "healthy":
                return
            if status in ("unhealthy", "exited", "dead") or time.monotonic() >= deadline:
                raise CodeContextUnavailable(f"the code server {self.name} is {status or 'not running'}: {self._logs()[-500:].strip()}")
            time.sleep(1)

    def _status(self) -> str:
        done = subprocess.run(
            ["docker", "inspect", self.name, "--format", "{{if .State.Health}}{{.State.Health.Status}}{{else}}{{.State.Status}}{{end}}"],
            capture_output=True,
            text=True,
            check=False,
        )
        return done.stdout.strip() if done.returncode == 0 else ""

    def _logs(self) -> str:
        done = subprocess.run(["docker", "logs", self.name], capture_output=True, text=True, check=False)
        return done.stdout + done.stderr if done.returncode == 0 else ""

    def stop(self) -> None:
        self.logs_dir.mkdir(parents=True, exist_ok=True)
        (self.logs_dir / "codeserver.log").write_text(self._logs(), encoding="utf-8")
        subprocess.run(["docker", "rm", "-f", self.name], capture_output=True, check=False)


def wait_for_code_tools(client: Client, timeout_sec: float = CODE_TOOLS_WAIT_SEC, sleep: Callable[[float], None] = time.sleep) -> None:
    deadline = time.monotonic() + timeout_sec
    while True:
        try:
            problem = orca.code_tools_problem(client.mcp_tools(orca.CODE_SOURCE))
        except ApiError as error:
            raise CodeContextUnavailable(f"listing the tools of {orca.CODE_SOURCE} failed: {error}") from None
        if problem is None:
            return
        if time.monotonic() >= deadline:
            raise CodeContextUnavailable(f"the tools of {orca.CODE_SOURCE} were not approved within {timeout_sec:.0f} seconds: {problem}")
        sleep(2)


def stdout_of(result, what: str) -> str:
    if result.return_code != 0:
        raise orca.UnsupportedTask(f"{what} failed with {result.return_code}: {(result.stderr or '').strip()}")
    return (result.stdout or "").strip()


def host_networks(container_id: str) -> list[str]:
    done = subprocess.run(
        ["docker", "inspect", container_id, "--format", "{{json .NetworkSettings.Networks}}"],
        capture_output=True,
        text=True,
        check=False,
    )
    if done.returncode != 0:
        raise orca.UnsupportedTask(f"docker inspect {container_id} failed: {done.stderr.strip()}")
    return list(json.loads(done.stdout))


def container_by_project(project: str) -> str:
    done = subprocess.run(
        [
            "docker",
            "ps",
            "-q",
            "--filter",
            f"label=com.docker.compose.project={project}",
            "--filter",
            "label=com.docker.compose.service=main",
        ],
        capture_output=True,
        text=True,
        check=False,
    )
    found = done.stdout.split()
    if done.returncode != 0 or len(found) != 1:
        raise orca.UnsupportedTask(f"expected one main container in compose project {project}: {done.stderr.strip() or found}")
    return found[0]


def copy_code_out(container_id: str, target: Path) -> Path:
    done = subprocess.run(
        ["docker", "cp", f"{container_id}:{orca.CODE_DIR}", str(target)], capture_output=True, text=True, check=False
    )
    if done.returncode != 0:
        raise orca.UnsupportedTask(f"docker cp of {orca.CODE_DIR} failed: {done.stderr.strip()}")
    return target / Path(orca.CODE_DIR).name


class OrcaAgent(BaseAgent):
    SUPPORTS_ATIF = True

    def __init__(self, logs_dir: Path, model_name: str | None = None, *args, **kwargs):
        harness = {name: kwargs.pop(name) for name in ("logger", "mcp_servers", "skills_dir", "extra_env") if name in kwargs}
        super().__init__(logs_dir, model_name, *args, **harness)
        self.options = orca.Options(**kwargs)

    @staticmethod
    def name() -> str:
        return AGENT_NAME

    def version(self) -> str | None:
        return AGENT_VERSION

    @property
    def _ledger(self) -> SpendLedger | None:
        return self.options.spend_ledger()

    def _provider_and_model(self) -> tuple[str, str | None]:
        return split_model(self.model_name)

    def _llm_key(self, provider: str) -> str | None:
        path = self.extra_env.get(LLM_KEY_FILE_ENV) or os.environ.get(LLM_KEY_FILE_ENV)
        return llm_key(provider, path, " in the environment or with --ae")

    async def setup(self, environment: BaseEnvironment) -> None:
        self._provider_and_model()
        options = self.options
        if options.code_context == "codeserver" and not await asyncio.to_thread(image_present, options.codeserver_image):
            raise CodeContextUnavailable(
                f"the code server image {options.codeserver_image} is not on this host: build it from the repository root with "
                f"docker build -f tools/codeserver/Dockerfile -t {options.codeserver_image} . "
                "or pass --ak code_context=off to run without source code"
            )
        ledger = self._ledger
        if ledger is not None:
            await asyncio.to_thread(ledger.ensure_room)
        for image in (self.options.server_image, POSTGRES_IMAGE):
            await asyncio.to_thread(ensure_image, image)

    async def run(self, instruction: str, environment: BaseEnvironment, context: AgentContext) -> None:
        options = self.options
        deadline = time.monotonic() + options.wall_timeout_sec
        ledger = self._ledger
        if ledger is not None:
            await asyncio.to_thread(ledger.ensure_room)
        task_toml = (environment.environment_dir.parent / "task.toml").read_text(encoding="utf-8")
        as_of = orca.as_of(task_toml, instruction)
        wait = max(int(deadline - time.monotonic()), 1)
        ready = await environment.exec(
            f"until [ -f {orca.ENV_READY} ]; do sleep 2; done; cat {orca.ENV_PORTS}", timeout_sec=wait
        )
        endpoints = orca.Endpoints.from_ports_file(stdout_of(ready, "waiting for the trial's services"))
        container_id, network = await self._locate(environment)
        provider, model = self._provider_and_model()
        served = options.code_context == "codeserver"
        question = orca.question(instruction, as_of, orca.code_note(options.code_context))
        config = ServerConfig(
            image=options.server_image,
            network=network,
            llm_provider=provider,
            llm_model=model,
            llm_effort=options.llm_effort,
            **options.server_settings(),
            run_max_cost_usd=options.run_max_cost_usd,
            replay_dir=Path(options.replay_dir) if options.replay_dir else None,
            extra_env=orca.code_settings() if served else (),
        )
        stack = Stack(
            config,
            orca.datasources_yaml(endpoints),
            self.logs_dir,
            self._llm_key(provider),
            extra_files=orca.code_files() if served else None,
        )
        notes = [
            orca.SPANS_NOTE_LINE,
            options.grounding_note(),
            options.loop_note(),
            options.code_mode_note(),
            "scores: judged outside the published ORCA-bench judge, so not comparable with leaderboard numbers",
        ]
        workdir = tempfile.TemporaryDirectory(prefix="orca-code-")
        code_server: CodeServer | None = None
        try:
            if served:
                code_dir = await asyncio.to_thread(copy_code_out, container_id, Path(workdir.name))
                await asyncio.to_thread(make_readable, code_dir)
                code_server = CodeServer(options.codeserver_image, network, code_dir, self.logs_dir)
                await asyncio.to_thread(code_server.start)
            await stack.start()
            client = Client(stack.base_url, stack.key)
            if served:
                await asyncio.to_thread(wait_for_code_tools, client)
            notes.append(orca.code_note_line(options))
            orca.write_notes(self.logs_dir, notes)
            request = await self._investigate(client, question, as_of, deadline, instruction, context)
            await self._finish(request, instruction, context, environment)
        finally:
            try:
                await asyncio.to_thread(stack.stop)
            finally:
                if code_server is not None:
                    await asyncio.to_thread(code_server.stop)
                workdir.cleanup()

    async def _locate(self, environment: BaseEnvironment) -> tuple[str, str]:
        container_id = stdout_of(await environment.exec("cat /etc/hostname"), "reading the main container's hostname")
        try:
            if not container_id:
                raise orca.UnsupportedTask("the main container reports no hostname")
            return container_id, orca.otel_network(await asyncio.to_thread(host_networks, container_id))
        except orca.UnsupportedTask:
            project = orca.compose_project(environment.session_id)
            container_id = await asyncio.to_thread(container_by_project, project)
            return container_id, orca.otel_network(await asyncio.to_thread(host_networks, container_id))

    async def _investigate(
        self, client: Client, question: str, as_of: str, deadline: float, instruction: str, context: AgentContext
    ) -> dict:
        body = orca.start_body(question, as_of)
        request, timeout = await asyncio.to_thread(run_to_end, client, body, deadline - time.monotonic(), self._record_spend)
        if timeout is not None:
            self._save(request, instruction, context)
            raise timeout
        return request

    def _record_spend(self, request: dict | None) -> None:
        record_spend(self._ledger, self.logs_dir.parent.name, request)

    def _save(self, request: dict, instruction: str, context: AgentContext) -> None:
        self.logs_dir.mkdir(parents=True, exist_ok=True)
        (self.logs_dir / "run.json").write_text(json.dumps(request, indent=2) + "\n", encoding="utf-8")
        trajectory = atif.build_trajectory(
            request, instruction, agent_name=AGENT_NAME, agent_version=AGENT_VERSION, model_name=self.model_name
        )
        (self.logs_dir / "trajectory.json").write_text(json.dumps(trajectory, indent=2) + "\n", encoding="utf-8")
        usage = atif.Usage.from_request(request)
        context.n_input_tokens = usage.prompt_tokens
        context.n_cache_tokens = usage.cache_read_tokens
        context.n_output_tokens = usage.output_tokens
        context.cost_usd = usage.cost_usd

    async def _finish(
        self, request: dict, instruction: str, context: AgentContext, environment: BaseEnvironment
    ) -> None:
        self._save(request, instruction, context)
        report = orca.report_for(request)
        if report is None:
            state = request.get("failure_code") or request.get("state")
            raise RunEndedWithoutFinding(f"the run ended {state} with no finding, so no report was written")
        local = self.logs_dir / "report.md"
        local.write_text(report, encoding="utf-8")
        await environment.upload_file(local, REPORT_STAGING)
        check = "test -s" if report else "test -f"
        written = await environment.exec(f"cp {REPORT_STAGING} {orca.REPORT_PATH} && {check} {orca.REPORT_PATH}")
        if written.return_code != 0:
            raise ReportNotWritten(f"writing {orca.REPORT_PATH} failed with {written.return_code}: {(written.stderr or '').strip()}")
