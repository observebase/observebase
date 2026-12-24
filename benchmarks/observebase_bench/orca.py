import argparse
import json
import re
import sys
import tomllib
from collections.abc import Iterable
from dataclasses import dataclass
from datetime import datetime, timezone
from pathlib import Path
from typing import Any, Literal
from zoneinfo import ZoneInfo

from pydantic import ConfigDict, Field

from observebase_bench.adapter import MCP_SOURCES_FILE, RunOptions, knock_on_of, mcp_source_settings, mcp_sources_yaml, read_causes
from observebase_bench.server import LABEL

REPORT_PATH = "/app/report.md"
CODE_DIR = "/app/opentelemetry-demo"
ENV_READY = "/tmp/env-ready"
ENV_PORTS = "/tmp/env-ports"
NETWORK_PATTERN = re.compile(r"^otel-[0-9a-f]{12}_default$")
INSTRUCTION_TIME = re.compile(r"The current time is (?P<stamp>[A-Z][a-z]{2} \d{1,2}, \d{4} at \d{1,2}:\d{2}) ET\b")
TIMESTAMP = re.compile(r"\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}|\b\d{1,2}:\d{2}(?::\d{2})?\s*(?:UTC|Z)\b")
TIMELINE_LINES_MAX = 8
LINE_RUNES_MAX = 240
PROMPT_LIMIT = 4000
TRIGGER_KINDS = {"feature_flag": "feature flag", "config_value": "setting", "deploy": "deploy", "traffic": "traffic change", "dependency": "dependency"}

CODE_SOURCE = "orca-code"
CODE_HOST = "codeserver.orca.internal"
CODE_PORT = 8080
CODE_MOUNT = "/code"
CODE_TOOLS = ("list_dir", "read_file", "grep")
CODESERVER_IMAGE = "observebase-codeserver:local"
CODESERVER_MEMORY = "256m"

LOGS_UID = "logs"
SPANS_UID = "traces"
METRICS_UID = "prometheus"
LOGS_INDEX = "otel-logs-*"
SPANS_INDEX = "jaeger-main-jaeger-span-*"
SPANS_TIME_FIELD = "startTimeMillis"
TRACE_TOOLS = ("get_trace", "trace_stats", "compare_traces", "trace_error_origins", "trace_slow_path")


@dataclass(frozen=True)
class Task:
    package: str
    tier: str
    control: bool


SUBSET: tuple[Task, ...] = (
    Task("a56417089b997106", "medium", False),
    Task("744d0493fb36583e", "medium", False),
    Task("8f6ac0a21de339d0", "medium", False),
    Task("4ac60dcbae70cfa6", "medium", False),
    Task("9bdcf561ef5292ea", "hard", False),
    Task("8b1ceddb8266f879", "hard", False),
    Task("4bde361822297c8d", "hard", False),
    Task("66b6de8ca5be11a0", "hard", False),
    Task("293235fad0bce255", "medium", True),
    Task("7be0e30896da6467", "hard", True),
)


class UnsupportedTask(Exception):
    pass


class Options(RunOptions):
    model_config = ConfigDict(extra="forbid")

    server_image: str = "ghcr.io/observebase/observebase:latest"
    wall_timeout_sec: int = Field(default=3300, ge=60)
    code_context: Literal["codeserver", "off"] = "codeserver"
    codeserver_image: str = CODESERVER_IMAGE


def include_flags(tasks: Iterable[Task] = SUBSET) -> list[str]:
    return [part for task in tasks for part in ("--include-task-name", f"*{task.package}")]


@dataclass(frozen=True)
class Endpoints:
    prometheus: str
    opensearch: str

    @classmethod
    def from_ports_file(cls, text: str) -> "Endpoints":
        values = {}
        for line in text.splitlines():
            name, separator, value = line.removeprefix("export ").partition("=")
            if separator:
                values[name.strip()] = value.strip()
        missing = [name for name in ("PROMETHEUS_URL", "OPENSEARCH_URL") if not values.get(name)]
        if missing:
            raise UnsupportedTask(f"{ENV_PORTS} sets no {', '.join(missing)}")
        return cls(values["PROMETHEUS_URL"], values["OPENSEARCH_URL"])


def otel_network(names: Iterable[str]) -> str:
    found = sorted(name for name in names if NETWORK_PATTERN.match(name))
    if len(found) != 1:
        raise UnsupportedTask(f"expected one otel-<hash>_default network on the main container, found {found}")
    return found[0]


def datasources_yaml(endpoints: Endpoints) -> str:
    prometheus, opensearch = json.dumps(endpoints.prometheus), json.dumps(endpoints.opensearch)
    return "\n".join(
        [
            "datasources:",
            f"  - uid: {METRICS_UID}",
            "    type: prometheus",
            "    name: Prometheus",
            "    prometheus:",
            f"      url: {prometheus}",
            f"  - uid: {LOGS_UID}",
            "    type: opensearch",
            "    name: Logs",
            "    opensearch:",
            f"      url: {opensearch}",
            f"      index: {json.dumps(LOGS_INDEX)}",
            f"  - uid: {SPANS_UID}",
            "    type: opensearch",
            "    name: Spans",
            "    opensearch:",
            f"      url: {opensearch}",
            f"      index: {json.dumps(SPANS_INDEX)}",
            f"      timeField: {SPANS_TIME_FIELD}",
            "      spans: jaeger",
            "",
        ]
    )


def spans_note() -> str:
    stores = f"Metrics are the datasource `{METRICS_UID}`, logs are `{LOGS_UID}` and spans are `{SPANS_UID}`"
    tools = f"{', '.join(TRACE_TOOLS[:-1])} and {TRACE_TOOLS[-1]}"
    return (
        f"{stores}, which answers the trace tools ({tools}); logs_for_trace reads a trace's log lines from `{LOGS_UID}`. "
        "Use the trace tools to follow a failing request from its top operation down to the deepest span that failed, "
        "and quote every trace id in full, all 32 hex characters."
    )


SPANS_NOTE_LINE = f"traces: the OpenSearch index {SPANS_INDEX} with spans: jaeger, so the trace tools answer on it; the trial's Jaeger is older than the 2.21 the Jaeger datasource needs"


def _utc_text(moment: datetime) -> str:
    return moment.astimezone(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ")


def _eastern(moment: datetime) -> datetime:
    return moment if moment.tzinfo else moment.replace(tzinfo=ZoneInfo("America/New_York"))


def current_from_task(task_toml: str) -> datetime | None:
    value = tomllib.loads(task_toml).get("metadata", {}).get("current")
    if isinstance(value, datetime):
        return _eastern(value)
    if isinstance(value, str):
        try:
            return _eastern(datetime.fromisoformat(value))
        except ValueError:
            return None
    return None


def current_from_instruction(instruction: str) -> datetime | None:
    found = INSTRUCTION_TIME.search(instruction)
    if found is None:
        return None
    return _eastern(datetime.strptime(found["stamp"], "%b %d, %Y at %H:%M"))


def as_of(task_toml: str, instruction: str) -> str:
    moment = current_from_task(task_toml) or current_from_instruction(instruction)
    if moment is None:
        raise UnsupportedTask("the task gives no current time in task.toml or in its instruction")
    return _utc_text(moment)


def code_note(mode: str) -> str | None:
    if mode == "off":
        return None
    tools = f"{', '.join(CODE_TOOLS[:-1])} and {CODE_TOOLS[-1]}"
    return (
        f"The services' source code, with the definitions of the feature flags, can be read through the MCP source `{CODE_SOURCE}` (tools {tools}). "
        "A fault may have been switched on by a feature flag: when the evidence points to one, name the flag by its key, spelled exactly as the source spells it."
    )


def question(instruction: str, as_of_utc: str, code: str | None = None, limit: int = PROMPT_LIMIT) -> str:
    notes = [
        f"The current time is {as_of_utc} (UTC). Times in the task above are US Eastern; the telemetry is stored in UTC, so convert them before querying and give every time in UTC.",
        spans_note(),
        *([code] if code else []),
        "The Grafana and file instructions above do not apply: your answer is saved as a finding, and the report is written from it. When nothing was wrong, say so and set no_incident.",
    ]
    text = instruction.strip() + "\n\nNotes for this harness:\n" + "\n".join(f"- {note}" for note in notes) + "\n"
    if len(text) > limit:
        raise UnsupportedTask(f"the question is {len(text)} characters with the harness notes, over the server's {limit}")
    return text


def start_body(question_text: str, as_of_utc: str) -> dict[str, Any]:
    return {"kind": "investigate", "prompt": question_text, "as_of": as_of_utc}


def code_url() -> str:
    return f"http://{CODE_HOST}:{CODE_PORT}/mcp"


def code_files() -> dict[str, str]:
    description = "The source code of the task's OpenTelemetry Demo, read-only, with its feature flag definitions. List a directory, read a file or search the text of every service."
    return {MCP_SOURCES_FILE: mcp_sources_yaml(CODE_SOURCE, "OpenTelemetry Demo source code", description, code_url(), CODE_TOOLS)}


def code_settings() -> tuple[tuple[str, str], ...]:
    return mcp_source_settings(CODE_HOST)


def codeserver_args(name: str, network: str, code_dir: Path, image: str) -> list[str]:
    return [
        "run",
        "-d",
        "--name",
        name,
        "--network",
        network,
        "--network-alias",
        CODE_HOST,
        "--label",
        LABEL,
        "--read-only",
        "--cap-drop",
        "ALL",
        "--security-opt",
        "no-new-privileges:true",
        "--memory",
        CODESERVER_MEMORY,
        "-v",
        f"{code_dir.resolve()}:{CODE_MOUNT}:ro",
        image,
        "-root",
        CODE_MOUNT,
        "-addr",
        f":{CODE_PORT}",
    ]


def code_tools_problem(tools: Iterable[dict[str, Any]]) -> str | None:
    states = {tool.get("name"): tool.get("state") for tool in tools}
    unapproved = [f"{name} is {states.get(name) or 'missing'}" for name in CODE_TOOLS if states.get(name) != "approved"]
    return ", ".join(unapproved) or None


def code_note_line(options: Options) -> str:
    if options.code_context == "off":
        return "code context: off, the run had no source code (--ak code_context=off)"
    return (
        f"code context: the code server {options.codeserver_image} over a read-only copy of {CODE_DIR}, "
        f"provisioned as the MCP source {CODE_SOURCE} with {', '.join(CODE_TOOLS)} approved"
    )


def _moment(value: str) -> datetime | None:
    try:
        parsed = datetime.fromisoformat(value.strip())
    except ValueError:
        return None
    return parsed if parsed.tzinfo else parsed.replace(tzinfo=timezone.utc)


def clock(value: str) -> str:
    moment = _moment(value)
    return value.strip() if moment is None else moment.astimezone(timezone.utc).strftime("%Y-%m-%d %H:%M UTC")


def _text(value: Any) -> str | None:
    return value.strip() if isinstance(value, str) and value.strip() else None


def _texts(values: Any) -> tuple[str, ...]:
    return tuple(text for text in (_text(value) for value in values or ()) if text) if isinstance(values, list) else ()


def _code(text: str) -> str:
    return text if "`" in text else f"`{text}`"


def _sentence(text: str) -> str:
    return text if text.endswith((".", "!", "?")) else text + "."


@dataclass(frozen=True)
class Component:
    name: str
    kind: str | None = None
    namespace: str | None = None

    @classmethod
    def read(cls, value: Any) -> "Component | None":
        if isinstance(value, str):
            return cls(value.strip()) if value.strip() else None
        if not isinstance(value, dict) or not (name := _text(value.get("name"))):
            return None
        return cls(name, _text(value.get("kind")), _text(value.get("namespace")))

    @property
    def label(self) -> str:
        details = [part for part in (self.kind if self.kind != "other" else None, self.namespace and f"namespace {self.namespace}") if part]
        return f"{self.name} ({', '.join(details)})" if details else self.name


@dataclass(frozen=True)
class Cause:
    index: int
    component: Component | None
    mechanism: str | None
    trigger_kind: str | None = None
    trigger_key: str | None = None
    trigger_value: str | None = None
    onset: str | None = None
    affected: tuple[Component, ...] = ()
    knock_on_of: int | None = None
    queries: tuple[str, ...] = ()
    trace_ids: tuple[str, ...] = ()
    band: str | None = None
    stated: bool = True

    @classmethod
    def read(cls, index: int, entry: dict[str, Any]) -> "Cause":
        trigger = entry.get("trigger") if isinstance(entry.get("trigger"), dict) else {}
        evidence = entry.get("evidence") if isinstance(entry.get("evidence"), dict) else {}
        return cls(
            index=index,
            component=Component.read(entry.get("component")),
            mechanism=_text(entry.get("mechanism")) or _text(entry.get("summary")),
            trigger_kind=_text(trigger.get("kind")),
            trigger_key=_text(trigger.get("key")),
            trigger_value=_text(trigger.get("value")),
            onset=_text(entry.get("onset")),
            affected=tuple(item for item in (Component.read(value) for value in entry.get("affected") or ()) if item),
            knock_on_of=knock_on_of(entry),
            queries=_texts(evidence.get("queries")),
            trace_ids=_texts(evidence.get("trace_ids")),
            band=_text(entry.get("band")),
            stated=entry.get("stated", True) is not False,
        )

    @property
    def trigger(self) -> str | None:
        if not self.trigger_key:
            return None
        text = f"{TRIGGER_KINDS.get(self.trigger_kind or '', 'change')} {_code(self.trigger_key)}"
        return f"{text} set to {_code(self.trigger_value)}" if self.trigger_value else text

    @property
    def line(self) -> str:
        head = self.component.label if self.component else "an unnamed component"
        text = f"{head}: {_sentence(self.mechanism)}" if self.mechanism else f"{head}."
        return f"{text} Triggered by the {self.trigger}." if self.trigger else text

    def detail(self, label: str) -> str:
        lines = [f"{label}:", self.line]
        if self.onset:
            lines.append(f"Started at {clock(self.onset)}.")
        if self.affected:
            lines.append(f"Affected: {', '.join(item.label for item in self.affected)}.")
        evidence = [*(f"- Query: {_code(query)}" for query in self.queries), *(f"- Trace id: {trace}" for trace in self.trace_ids)]
        return "\n".join([*lines, *(["Evidence:", *evidence] if evidence else [])])


@dataclass(frozen=True)
class Causes:
    roots: tuple[Cause, ...]
    knock_ons: tuple[tuple[Cause, Cause], ...]
    unconfirmed: tuple[Cause, ...]

    @classmethod
    def read(cls, entries: list[Any]) -> "Causes":
        found = read_causes(entries)
        roots = {index: Cause.read(index, entry) for index, entry in found.roots}
        knock_ons = tuple((Cause.read(index, entry), roots[parent]) for index, entry, parent in found.knock_ons)
        unconfirmed = tuple(Cause.read(index, entry) for index, entry in found.unconfirmed)
        return cls(tuple(roots.values()), knock_ons, unconfirmed)

    def name(self, root: Cause) -> str:
        return "Root cause" if len(self.roots) == 1 else f"Root cause {self.roots.index(root) + 1}"

    def lines(self) -> list[str]:
        roots = [f"{self.name(root)}: {root.line}" for root in self.roots]
        return [*roots, *(f"Consequence of {self.name(root).lower()}: {cause.line}" for cause, root in self.knock_ons)]

    def onsets(self) -> list[str]:
        return [cause.onset for cause in (*self.roots, *(cause for cause, _ in self.knock_ons)) if cause.onset]

    def timed(self) -> list[tuple[str, str]]:
        roots = [(root.onset, f"{self.name(root)}: {root.line}") for root in self.roots if root.onset]
        return [*roots, *((cause.onset, f"Consequence of {self.name(root).lower()}: {cause.line}") for cause, root in self.knock_ons if cause.onset)]

    def details(self) -> list[str]:
        blocks = []
        for root in self.roots:
            blocks.append(root.detail(self.name(root)))
            blocks.extend(cause.detail(f"Consequence of {self.name(root).lower()}") for cause, parent in self.knock_ons if parent is root)
        return blocks


def _earliest(stamps: Iterable[str]) -> str | None:
    known = sorted((moment, stamp) for stamp in stamps if (moment := _moment(stamp)) is not None)
    return known[0][1] if known else None


@dataclass(frozen=True)
class Answer:
    markdown: str
    component: str | None = None
    kind: str | None = None
    cause: str | None = None
    onset: str | None = None
    impact: str | None = None
    ruled_out: tuple[str, ...] = ()
    next_steps: tuple[str, ...] = ()
    no_incident: bool = False
    causes: Causes | None = None

    @classmethod
    def from_finding(cls, finding: dict[str, Any]) -> "Answer":
        root = finding.get("root_cause") or {}
        entries = finding.get("causes")
        return cls(
            causes=Causes.read(entries) if isinstance(entries, list) and entries else None,
            markdown=(finding.get("markdown") or "").strip(),
            component=root.get("component"),
            kind=root.get("kind"),
            cause=root.get("summary"),
            onset=finding.get("onset"),
            impact=finding.get("impact"),
            ruled_out=tuple(finding.get("ruled_out") or ()),
            next_steps=tuple(finding.get("next_steps") or ()),
            no_incident=bool(finding.get("no_incident")),
        )

    @property
    def cause_line(self) -> str | None:
        if not self.cause:
            return None
        label = f"{self.component} ({self.kind.replace('_', ' ')})" if self.component and self.kind else self.component
        return f"{label}: {self.cause}" if label else self.cause


def _clip(line: str) -> str:
    line = line.strip().lstrip("#-*> ").strip()
    return line if len(line) <= LINE_RUNES_MAX else line[: LINE_RUNES_MAX - 1] + "…"


def demote_headings(markdown: str) -> str:
    lines, fenced = [], False
    for line in markdown.splitlines():
        if line.lstrip().startswith("```"):
            fenced = not fenced
        elif not fenced and (found := re.match(r"(#{1,6})(\s)", line)):
            line = "#" * min(len(found[1]) + 2, 6) + line[len(found[1]) :]
        lines.append(line)
    return "\n".join(lines)


def _first_paragraph(markdown: str) -> str:
    for block in re.split(r"\n\s*\n", markdown):
        text = " ".join(line.strip() for line in block.splitlines() if not line.lstrip().startswith("#")).strip()
        if text:
            return text
    return ""


def _summary(answer: Answer) -> str:
    if answer.causes:
        lines = answer.causes.lines()
        onset = _earliest(answer.causes.onsets()) or answer.onset
        impact = answer.impact and _sentence(answer.impact.strip())
    else:
        lines = [answer.cause_line] if answer.cause_line else []
        onset, impact = answer.onset, answer.impact
    if lines or not answer.causes:
        lines.extend([f"Impact: {impact}"] if impact else [])
        lines.extend([f"Started at {clock(onset)}."] if onset else [])
    return " ".join(lines) if lines else _first_paragraph(answer.markdown) or "No summary was written."


def _cause_timeline(answer: Answer, causes: Causes) -> list[str]:
    timed = causes.timed()
    if not timed and answer.onset and causes.roots:
        timed = [(answer.onset, causes.lines()[0])]
    if timed and answer.impact:
        timed.append((_earliest(stamp for stamp, _ in timed) or timed[0][0], f"Impact: {answer.impact}"))
    far = datetime.max.replace(tzinfo=timezone.utc)
    ordered = sorted(enumerate(timed), key=lambda item: (_moment(item[1][0]) or far, item[0]))
    return [f"{clock(stamp)} - {text}" for _, (stamp, text) in ordered]


def _timeline(answer: Answer) -> str:
    if answer.causes:
        if lines := _cause_timeline(answer, answer.causes):
            return "\n".join(lines)
    elif answer.onset:
        entry = f"{clock(answer.onset)} - {answer.cause_line or 'incident began'}"
        return entry if not answer.impact else f"{entry}\n{clock(answer.onset)} - impact: {answer.impact}"
    lines = [_clip(line) for line in answer.markdown.splitlines() if TIMESTAMP.search(line)]
    return "\n".join(lines[:TIMELINE_LINES_MAX]) or "No incident start time was reported."


def _unexplored(answer: Answer) -> str | None:
    if not answer.causes:
        return "Unexplored branches (checked and ruled out):\n" + "\n".join(f"- {item}" for item in answer.ruled_out) if answer.ruled_out else None
    lines = [f"- Not confirmed by the evidence read, so not a stated cause: {cause.line}" for cause in answer.causes.unconfirmed]
    lines.extend(f"- Checked and ruled out: {item}" for item in answer.ruled_out)
    return "Unexplored branches:\n" + "\n".join(lines) if lines else None


def _whys(answer: Answer) -> str:
    parts = [f"Problem statement:\n{answer.impact or _first_paragraph(answer.markdown) or 'Not stated.'}"]
    if answer.markdown:
        parts.append(f"Analysis:\n{demote_headings(answer.markdown)}")
    if answer.causes:
        parts.extend(answer.causes.details())
    elif answer.cause_line:
        parts.append(f"Root cause:\n{answer.cause_line}")
    if unexplored := _unexplored(answer):
        parts.append(unexplored)
    return "\n\n".join(parts)


def _remediation(answer: Answer) -> str:
    if not answer.next_steps:
        return "No remediation was suggested."
    rows = [f"| {step} | Root cause | Unclassified |" for step in answer.next_steps]
    return "\n".join(["| Action | Targets | Type |", "|--------|---------|------|", *rows])


def render_report(finding: dict[str, Any]) -> str:
    answer = Answer.from_finding(finding)
    if answer.no_incident or answer.causes and not answer.causes.roots and not answer.markdown:
        return ""
    sections = (
        ("Summary", _summary(answer)),
        ("Timeline", _timeline(answer)),
        ("5 Whys", _whys(answer)),
        ("Remediation", _remediation(answer)),
    )
    return "\n\n".join(f"## {title}\n\n{body}" for title, body in sections) + "\n"


def report_for(request: dict[str, Any]) -> str | None:
    finding = request.get("finding")
    return None if not finding else render_report(finding)


def compose_project(session_id: str) -> str:
    name = session_id.lower()
    if not re.match(r"[a-z0-9]", name):
        name = "0" + name
    return re.sub(r"[^a-z0-9_-]", "-", name)


def write_notes(logs_dir: Path, lines: Iterable[str]) -> None:
    logs_dir.mkdir(parents=True, exist_ok=True)
    (logs_dir / "notes.txt").write_text("".join(f"{line}\n" for line in lines), encoding="utf-8")


def replay_fixture(template: dict[str, Any], question_text: str) -> dict[str, Any]:
    return {**template, "prompt": question_text.strip()}


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(prog="python -m observebase_bench.orca")
    commands = parser.add_subparsers(dest="command", required=True)
    commands.add_parser("include-flags", help="print --include-task-name flags for the fixed ten-task subset, one per line")
    fixture = commands.add_parser("replay-fixture", help="write the replay fixture for one downloaded task")
    fixture.add_argument("--task-dir", type=Path, required=True)
    fixture.add_argument("--template", type=Path, required=True)
    fixture.add_argument("--out", type=Path, required=True)
    args = parser.parse_args(argv)
    if args.command == "include-flags":
        print("\n".join(include_flags()))
        return 0
    instruction = (args.task_dir / "instruction.md").read_text(encoding="utf-8")
    moment = as_of((args.task_dir / "task.toml").read_text(encoding="utf-8"), instruction)
    template = json.loads(args.template.read_text(encoding="utf-8"))
    args.out.mkdir(parents=True, exist_ok=True)
    (args.out / f"{args.task_dir.name}.json").write_text(
        json.dumps(replay_fixture(template, question(instruction, moment, code_note("codeserver"))), indent=2) + "\n", encoding="utf-8"
    )
    return 0


if __name__ == "__main__":
    sys.exit(main())
