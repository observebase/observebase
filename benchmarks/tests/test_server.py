import asyncio
import stat
import subprocess
import urllib.error
import urllib.request
from pathlib import Path
from types import SimpleNamespace

import pytest

from observebase_bench import server
from observebase_bench.o11y import Stores

STORES = Stores("http://prometheus:9090", "http://loki:3100", "http://tempo:3200")


def test_a_service_account_key_is_random_and_unpadded():
    first, second = server.new_key(), server.new_key()
    assert first != second
    assert first.startswith("obk_") and len(first) == 47 and "=" not in first


def test_the_service_accounts_file_gives_the_benchmark_account_admin():
    assert server.service_accounts_yaml("/etc/observebase/benchmark.key") == (
        'serviceAccounts:\n  - name: benchmark\n    role: admin\n    keyFile: "/etc/observebase/benchmark.key"\n'
    )


def test_the_datasources_file_points_each_store_uid_at_the_task_and_lists_grafana_aliases():
    assert server.datasources_yaml(STORES, {"prometheus": ["PBFA", "Prometheus"], "loki": []}).splitlines() == [
        "datasources:",
        "  - uid: prometheus", "    type: prometheus", "    name: Prometheus", '    grafanaUids: ["PBFA", "Prometheus"]', "    prometheus:", '      url: "http://prometheus:9090"',
        "  - uid: loki", "    type: loki", "    name: Loki", "    loki:", '      url: "http://loki:3100"',
        "  - uid: tempo", "    type: tempo", "    name: Tempo", "    tempo:", '      url: "http://tempo:3200"',
    ]


BASE_ENV = {
    "OBSERVEBASE_DATABASE_URL": "postgres://db",
    "OBSERVEBASE_PUBLIC_URL": "http://localhost:8080",
    "OBSERVEBASE_SERVICE_ACCOUNTS_FILE": "/etc/observebase/service-accounts.yaml",
    "OBSERVEBASE_DATASOURCES_FILE": "/etc/observebase/datasources.yaml",
}


@pytest.mark.parametrize(
    ("config", "extra"),
    [
        (server.ServerConfig("img", "net", "replay"), {"OBSERVEBASE_LLM_PROVIDER": "replay"}),
        (
            server.ServerConfig(
                "img", "net", "anthropic", llm_model="claude", llm_effort="high", investigation_calls=20, investigation_loop=False, investigation_calls_max=40,
                finding_grounding="enforce", investigation_brief="off", code_mode=True, run_max_cost_usd=0.5, replay_dir=Path("fixtures"), extra_env=(("OBSERVEBASE_OUTBOUND_DOMAINS", "code"),),
            ),
            {
                "OBSERVEBASE_LLM_PROVIDER": "anthropic", "OBSERVEBASE_LLM_MODEL": "claude", "OBSERVEBASE_LLM_EFFORT": "high", "OBSERVEBASE_AGENT_INVESTIGATION_CALLS": "20",
                "OBSERVEBASE_AGENT_INVESTIGATION_LOOP": "false", "OBSERVEBASE_AGENT_INVESTIGATION_CALLS_MAX": "40", "OBSERVEBASE_AGENT_FINDING_GROUNDING": "enforce",
                "OBSERVEBASE_AGENT_INVESTIGATION_BRIEF": "off", "OBSERVEBASE_AGENT_CODE_MODE": "true", "OBSERVEBASE_AGENT_RUN_MAX_COST_USD": "0.5",
                "OBSERVEBASE_OUTBOUND_DOMAINS": "code", "OBSERVEBASE_LLM_REPLAY_DIR": server.FIXTURES_DIR,
            },
        ),
    ],
)
def test_the_server_environment_sends_only_the_settings_that_are_set(config, extra):
    assert server.server_env(config, "postgres://db") == {**BASE_ENV, **extra}


def test_postgres_runs_labelled_on_the_task_network_with_its_data_in_memory():
    args = server.postgres_args("pg", "net", "pw")
    assert args[:8] == ["run", "-d", "--name", "pg", "--network", "net", "--label", "observebase-bench"]
    assert ["--tmpfs", "/var/lib/postgresql"] == args[8:10] and "POSTGRES_PASSWORD=pw" in args and args[-1] == server.POSTGRES_IMAGE


def test_the_server_publishes_its_port_on_loopback_and_mounts_its_config_read_only(tmp_path: Path):
    config = server.ServerConfig("img:1", "net", "replay", replay_dir=tmp_path, add_hosts=("host.docker.internal:host-gateway",))
    args = server.server_args("srv", config, {"A": "1"}, Path("/cfg"), Path("/llm.env"))
    assert args == [
        "run", "-d", "--name", "srv", "--network", "net", "--label", "observebase-bench", "-p", "127.0.0.1::8080", "-v", "/cfg:/etc/observebase:ro",
        "-v", f"{tmp_path.resolve()}:{server.FIXTURES_DIR}:ro", "--add-host", "host.docker.internal:host-gateway", "--env-file", "/llm.env", "-e", "A=1", "img:1",
    ]
    assert "--env-file" not in server.server_args("srv", server.ServerConfig("img", "net", "replay"), {}, Path("/cfg"), None)


def test_the_published_port_is_read_from_docker_port():
    assert server.parse_published_port("127.0.0.1:49153\n[::1]:49153\n") == 49153
    for output in ("", "127.0.0.1:\n"):
        with pytest.raises(server.StackError, match="printed no host port"):
            server.parse_published_port(output)


def test_waiting_gives_up_with_what_did_not_become_ready():
    asyncio.run(server.wait_until(lambda: True, "postgres", 0))
    with pytest.raises(server.StackError, match="the server did not become ready within 0 seconds"):
        asyncio.run(server.wait_until(lambda: False, "the server", 0))


class Docker:
    def __init__(self, failing: set[str] = frozenset()):
        self.calls: list[list[str]] = []
        self.failing = failing

    def __call__(self, args, **kwargs):
        self.calls.append(list(args))
        command = args[1]
        code = 1 if command in self.failing else 0
        stdout = {"port": "127.0.0.1:49153\n", "logs": "server output\n"}.get(command, "")
        return SimpleNamespace(returncode=code, stdout=stdout if kwargs.get("text") else stdout.encode(), stderr="no such image" if code else "")


def test_an_image_is_pulled_only_when_it_is_missing(monkeypatch):
    docker = Docker()
    monkeypatch.setattr(subprocess, "run", docker)
    server.ensure_image("present")
    docker.failing = {"image"}
    server.ensure_image("missing")
    assert [call[1:] for call in docker.calls] == [["image", "inspect", "present"], ["image", "inspect", "missing"], ["pull", "missing"]]
    docker.failing = {"image", "pull"}
    with pytest.raises(server.StackError, match="docker pull failed: no such image"):
        server.ensure_image("missing")


def test_the_stack_starts_postgres_then_the_server_and_stops_both_keeping_the_log(monkeypatch, tmp_path: Path):
    docker = Docker()
    monkeypatch.setattr(subprocess, "run", docker)
    seen = []

    class Ready:
        status = 200

        def __enter__(self):
            return self

        def __exit__(self, *exc):
            return False

    def urlopen(url, timeout):
        seen.append(url)
        return Ready()

    monkeypatch.setattr(urllib.request, "urlopen", urlopen)
    stack = server.Stack(server.ServerConfig("img", "net", "anthropic"), "datasources: []\n", tmp_path / "logs", "sk-secret", {"mcp-sources.yaml": "mcpSources: []\n"})
    workdir = Path(stack._workdir.name)
    asyncio.run(stack.start())
    assert stack.base_url == "http://127.0.0.1:49153"
    assert seen == ["http://127.0.0.1:49153/readyz"]
    config_dir = workdir / "config"
    assert sorted(path.name for path in config_dir.iterdir()) == ["benchmark.key", "datasources.yaml", "mcp-sources.yaml", "service-accounts.yaml"]
    assert (config_dir / "benchmark.key").read_text() == stack.key + "\n"
    assert stat.S_IMODE((config_dir / "datasources.yaml").stat().st_mode) == 0o644
    env_file = workdir / "llm.env"
    assert env_file.read_text() == "OBSERVEBASE_LLM_API_KEY=sk-secret\n" and stat.S_IMODE(env_file.stat().st_mode) == 0o600
    run_server = next(call for call in docker.calls if stack.server_name in call and call[1] == "run")
    assert ["--env-file", str(env_file)] == run_server[run_server.index("--env-file") : run_server.index("--env-file") + 2]
    assert not any("sk-secret" in part for call in docker.calls for part in call)
    assert any(part.startswith("OBSERVEBASE_DATABASE_URL=postgres://observebase:") and stack.postgres_name in part for part in run_server)
    stack.stop()
    assert (tmp_path / "logs" / "server.log").read_text() == "server output\n"
    assert docker.calls[-1] == ["docker", "rm", "-f", stack.server_name, stack.postgres_name]
    assert not workdir.exists()


def test_the_server_is_not_ready_until_readyz_answers(monkeypatch):
    def refuse(url, timeout):
        raise urllib.error.URLError("connection refused")

    monkeypatch.setattr(urllib.request, "urlopen", refuse)
    assert server._ready("http://127.0.0.1:1/readyz") is False
