import json
from pathlib import Path

import pytest

from observebase_bench import orca


@pytest.mark.parametrize("given", [{"code_context": "my.module:hook"}, {"span_index": False}, {"network": "x"}])
def test_options_refuse_an_unknown_code_context_and_unknown_fields(given):
    with pytest.raises(ValueError):
        orca.Options(**given)


def test_the_subset_is_ten_tasks_named_by_package_hash():
    flags = orca.include_flags()
    assert len(flags) == 20 and flags[:2] == ["--include-task-name", "*a56417089b997106"]
    assert sum(task.control for task in orca.SUBSET) == 2
    assert {task.tier for task in orca.SUBSET} == {"medium", "hard"}


def test_the_ports_file_gives_the_prometheus_and_opensearch_urls():
    text = "export PROMETHEUS_URL=http://prometheus:9090\nOPENSEARCH_URL = http://opensearch:9200 \n# comment\n"
    assert orca.Endpoints.from_ports_file(text) == orca.Endpoints("http://prometheus:9090", "http://opensearch:9200")
    with pytest.raises(orca.UnsupportedTask, match="sets no OPENSEARCH_URL"):
        orca.Endpoints.from_ports_file("PROMETHEUS_URL=x\n")


def test_the_trial_network_is_the_one_otel_compose_network():
    assert orca.otel_network(["bridge", "otel-0123456789ab_default"]) == "otel-0123456789ab_default"
    for names in (["bridge"], ["otel-0123456789ab_default", "otel-ba9876543210_default"], ["otel-xyz_default"]):
        with pytest.raises(orca.UnsupportedTask, match="expected one otel-<hash>_default network"):
            orca.otel_network(names)


def test_the_datasources_read_spans_as_a_trace_source():
    endpoints = orca.Endpoints("http://prometheus:9090", "http://opensearch:9200")
    with_spans = orca.datasources_yaml(endpoints)
    assert with_spans.splitlines()[:6] == ["datasources:", "  - uid: prometheus", "    type: prometheus", "    name: Prometheus", "    prometheus:", '      url: "http://prometheus:9090"']
    assert '      index: "otel-logs-*"' in with_spans and '      index: "jaeger-main-jaeger-span-*"' in with_spans
    assert with_spans.endswith("      timeField: startTimeMillis\n      spans: jaeger\n")


def test_the_span_note_names_the_trace_tools():
    assert "answers the trace tools (get_trace, trace_stats, compare_traces, trace_error_origins and trace_slow_path)" in orca.spans_note()


@pytest.mark.parametrize(
    ("task_toml", "instruction", "as_of"),
    [
        ("[metadata]\ncurrent = 2026-04-03T14:05:00\n", "", "2026-04-03T18:05:00Z"),
        ('[metadata]\ncurrent = "2026-01-10T09:00:00"\n', "", "2026-01-10T14:00:00Z"),
        ('[metadata]\ncurrent = "2026-04-03T14:05:00+00:00"\n', "", "2026-04-03T14:05:00Z"),
        ('[metadata]\ncurrent = "soon"\n', "The current time is Apr 3, 2026 at 9:30 ET.", "2026-04-03T13:30:00Z"),
        ("[metadata]\ncurrent = 3\n", "The current time is Dec 24, 2026 at 23:15 ET", "2026-12-25T04:15:00Z"),
    ],
)
def test_as_of_is_the_task_current_time_read_as_us_eastern_and_written_in_utc(task_toml, instruction, as_of):
    assert orca.as_of(task_toml, instruction) == as_of


def test_a_task_without_a_current_time_is_unsupported():
    with pytest.raises(orca.UnsupportedTask, match="no current time"):
        orca.as_of("", "What happened?")


def test_the_question_adds_the_harness_notes_and_stays_within_the_prompt_limit():
    text = orca.question("  What broke?  ", "2026-04-03T18:05:00Z", orca.code_note("codeserver"))
    lines = text.splitlines()
    assert lines[:3] == ["What broke?", "", "Notes for this harness:"]
    assert lines[3].startswith("- The current time is 2026-04-03T18:05:00Z (UTC). Times in the task above are US Eastern")
    assert "the MCP source `orca-code` (tools list_dir, read_file and grep)" in text and text.endswith("set no_incident.\n")
    assert orca.code_note("off") is None and "source code" not in orca.question("Q", "T", None)
    with pytest.raises(orca.UnsupportedTask, match="over the server's 4000"):
        orca.question("Q" * 3500, "T")
    assert orca.start_body("Q", "T") == {"kind": "investigate", "prompt": "Q", "as_of": "T"}


def test_the_code_server_runs_read_only_on_the_trial_network_and_is_provisioned_with_three_tools(tmp_path: Path):
    args = orca.codeserver_args("code-1", "otel-net", tmp_path, "codeserver:local")
    assert args[args.index("--network-alias") + 1] == "codeserver.orca.internal"
    assert {"--read-only", "--cap-drop", "ALL", "no-new-privileges:true"} <= set(args)
    assert args[-6:] == [f"{tmp_path.resolve()}:/code:ro", "codeserver:local", "-root", "/code", "-addr", ":8080"]
    sources = orca.code_files()["mcp-sources.yaml"]
    assert '    url: "http://codeserver.orca.internal:8080/mcp"' in sources and '    approve: ["list_dir", "read_file", "grep"]' in sources
    assert orca.code_settings()[1] == ("OBSERVEBASE_OUTBOUND_DOMAINS", "codeserver.orca.internal")


def test_code_tools_must_all_be_approved():
    approved = [{"name": name, "state": "approved"} for name in orca.CODE_TOOLS]
    assert orca.code_tools_problem(approved) is None
    assert orca.code_tools_problem([{"name": "list_dir", "state": "approved"}, {"name": "grep", "state": "pending"}]) == "read_file is missing, grep is pending"


@pytest.mark.parametrize(
    ("options", "line"),
    [
        (orca.Options(code_context="off"), "code context: off, the run had no source code (--ak code_context=off)"),
        (orca.Options(), "code context: the code server observebase-codeserver:local over a read-only copy of /app/opentelemetry-demo, provisioned as the MCP source orca-code with list_dir, read_file, grep approved"),
    ],
)
def test_the_notes_say_which_code_context_applied(options, line):
    assert orca.code_note_line(options) == line


@pytest.mark.parametrize(
    ("value", "text"),
    [("2026-04-03T14:05:00-04:00", "2026-04-03 18:05 UTC"), ("2026-04-03T18:05:00", "2026-04-03 18:05 UTC"), (" around six ", "around six")],
)
def test_times_in_the_report_are_written_in_utc(value, text):
    assert orca.clock(value) == text


CAUSES_FINDING = {
    "markdown": "# Analysis\nThe cart failed.\n```\n# not a heading\n```",
    "impact": "Checkout errors for 40% of users",
    "onset": "2026-04-03T18:00:00Z",
    "ruled_out": ["DNS"],
    "next_steps": ["Turn the flag off"],
    "causes": [
        {
            "component": {"name": "cart", "kind": "deployment", "namespace": "shop"},
            "mechanism": "Redis connections fail",
            "trigger": {"kind": "feature_flag", "key": "cartFailure", "value": "on"},
            "onset": "2026-04-03T18:05:00Z",
            "affected": [{"name": "frontend", "kind": "other"}, "checkout"],
            "evidence": {"queries": ["rate(errors[5m])"], "trace_ids": ["0123456789abcdef0123456789abcdef"]},
        },
        {"component": "checkout", "summary": "Retries pile up", "knock_on_of": 0, "onset": "2026-04-03T18:07:00-04:00"},
        {"component": {"name": "ad"}, "mechanism": "Ads slow", "stated": False},
    ],
}

CAUSES_REPORT = """## Summary

Root cause: cart (deployment, namespace shop): Redis connections fail. Triggered by the feature flag `cartFailure` set to `on`. Consequence of root cause: checkout: Retries pile up. Impact: Checkout errors for 40% of users. Started at 2026-04-03 18:05 UTC.

## Timeline

2026-04-03 18:05 UTC - Root cause: cart (deployment, namespace shop): Redis connections fail. Triggered by the feature flag `cartFailure` set to `on`.
2026-04-03 18:05 UTC - Impact: Checkout errors for 40% of users
2026-04-03 22:07 UTC - Consequence of root cause: checkout: Retries pile up.

## 5 Whys

Problem statement:
Checkout errors for 40% of users

Analysis:
### Analysis
The cart failed.
```
# not a heading
```

Root cause:
cart (deployment, namespace shop): Redis connections fail. Triggered by the feature flag `cartFailure` set to `on`.
Started at 2026-04-03 18:05 UTC.
Affected: frontend, checkout.
Evidence:
- Query: `rate(errors[5m])`
- Trace id: 0123456789abcdef0123456789abcdef

Consequence of root cause:
checkout: Retries pile up.
Started at 2026-04-03 22:07 UTC.

Unexplored branches:
- Not confirmed by the evidence read, so not a stated cause: ad: Ads slow.
- Checked and ruled out: DNS

## Remediation

| Action | Targets | Type |
|--------|---------|------|
| Turn the flag off | Root cause | Unclassified |
"""


def test_the_report_names_stated_root_causes_their_knock_ons_and_keeps_guesses_unexplored():
    assert orca.report_for({"finding": CAUSES_FINDING}) == CAUSES_REPORT


def test_several_root_causes_are_numbered_and_the_finding_onset_dates_causes_without_one():
    finding = {
        "markdown": "",
        "onset": "2026-04-03T18:00:00Z",
        "causes": [{"component": "a", "mechanism": "broke", "trigger": {"key": "limit"}}, {"component": None, "relation": "independent", "knock_on_of": 0}],
    }
    report = orca.render_report(finding)
    assert report.split("\n\n")[1] == "Root cause 1: a: broke. Triggered by the change `limit`. Root cause 2: an unnamed component. Started at 2026-04-03 18:00 UTC."
    assert "2026-04-03 18:00 UTC - Root cause 1: a: broke. Triggered by the change `limit`." in report
    assert "Problem statement:\nNot stated." in report


def test_an_older_finding_fills_the_report_from_its_root_cause_onset_and_ruled_out():
    report = orca.render_report({"markdown": "Body", "root_cause": {"component": "cart", "kind": "feature_flag", "summary": "flag on"}, "onset": "2026-04-03 18:00", "impact": "errors", "ruled_out": ["dns"]})
    assert "## Summary\n\ncart (feature flag): flag on Impact: errors Started at 2026-04-03 18:00 UTC." in report
    assert "## Timeline\n\n2026-04-03 18:00 UTC - cart (feature flag): flag on\n2026-04-03 18:00 UTC - impact: errors" in report
    assert "Root cause:\ncart (feature flag): flag on\n\nUnexplored branches (checked and ruled out):\n- dns" in report
    assert "2026-04-03 18:00 UTC - incident began" in orca.render_report({"markdown": "x", "onset": "2026-04-03T18:00:00Z"})


def test_a_markdown_only_finding_takes_its_summary_and_timeline_from_the_text():
    markdown = "## Findings\n\nAt 2026-04-03 18:00 errors rose.\n- 18:05 UTC peak\nno time here\n" + "".join(f"{n:02d}:00 UTC step {'x' * 300}\n" for n in range(10))
    report = orca.render_report({"markdown": markdown, "causes": [{"component": "x", "stated": False}]})
    summary, timeline = report.split("\n\n## ")[0:2]
    assert summary.startswith("## Summary\n\nAt 2026-04-03 18:00 errors rose. - 18:05 UTC peak no time here")
    lines = timeline.removeprefix("Timeline\n\n").splitlines()
    assert lines[:2] == ["At 2026-04-03 18:00 errors rose.", "18:05 UTC peak"] and len(lines) == 8
    assert len(lines[2]) == 240 and lines[2].endswith("…")
    assert "#### Findings" in report and "- Not confirmed by the evidence read, so not a stated cause: x." in report
    assert "No incident start time was reported." in orca.render_report({"markdown": "Nothing timed."})
    assert "## Summary\n\nNo summary was written." in orca.render_report({"markdown": ""})


@pytest.mark.parametrize(
    "finding",
    [{"markdown": "All fine.", "no_incident": True}, {"markdown": "", "causes": [{"component": "x", "stated": False}]}],
)
def test_no_incident_or_only_unconfirmed_causes_without_text_write_an_empty_report(finding):
    assert orca.render_report(finding) == ""


def test_a_run_without_a_finding_has_no_report():
    assert orca.report_for({"state": "failed"}) is None


@pytest.mark.parametrize(("session", "project"), [("Trial__AbC.1", "trial__abc-1"), ("_x", "0_x")])
def test_the_compose_project_is_the_session_id_as_docker_spells_it(session, project):
    assert orca.compose_project(session) == project


def test_the_replay_fixture_command_writes_the_question_the_trial_will_send(tmp_path: Path, capsys):
    task = tmp_path / "orca-task-a56417089b997106"
    task.mkdir()
    (task / "instruction.md").write_text("What broke? The current time is Apr 3, 2026 at 14:05 ET.")
    (task / "task.toml").write_text("[metadata]\n")
    template = tmp_path / "template.json"
    template.write_text(json.dumps({"prompt": "x", "turns": [1]}))
    args = ["replay-fixture", "--task-dir", str(task), "--template", str(template), "--out", str(tmp_path / "out")]
    assert orca.main(args) == 0
    fixture = json.loads((tmp_path / "out" / f"{task.name}.json").read_text())
    expected = orca.question("What broke? The current time is Apr 3, 2026 at 14:05 ET.", "2026-04-03T18:05:00Z", orca.code_note("codeserver"))
    assert fixture == {"prompt": expected.strip(), "turns": [1]}
    assert orca.main(["include-flags"]) == 0
    assert capsys.readouterr().out.splitlines()[:2] == ["--include-task-name", "*a56417089b997106"]


def test_notes_are_written_one_per_line(tmp_path: Path):
    orca.write_notes(tmp_path / "agent", ["a", "b"])
    assert (tmp_path / "agent" / "notes.txt").read_text() == "a\nb\n"
