import json
from pathlib import Path
from typing import Any

import pytest

from observebase_bench import results


def test_every_kept_result_file_is_valid_and_the_readme_table_is_up_to_date():
    readme = (results.RESULTS_DIR / "README.md").read_text(encoding="utf-8")
    assert results.render_readme(readme, results.load_runs(results.RESULTS_DIR)) == readme, "run python -m observebase_bench.results readme"


SERVER_LOG = '{"msg": "listening"}\nnot json\n{"msg": "starting observebase-server", "version": "0.1.6", "commit": "abc1234"}\n'


def write_trial(
    job: Path,
    name: str,
    task: str,
    reward: float | None,
    *,
    started: str = "2026-11-20T10:00:00",
    kwargs: dict[str, Any] | None = None,
    exception: Any = None,
    agent: bool = True,
    run: Any = None,
    judge: str | None = "claude-haiku-5-5@high",
    server_log: str = SERVER_LOG,
) -> Path:
    trial = job / name
    trial.mkdir(parents=True)
    result = {
        "task_name": task,
        "trial_name": name,
        "task_checksum": f"sha-{task}",
        "config": {"agent": {"model_name": "anthropic/claude-sonnet-5-5", "kwargs": kwargs or {}}},
        "agent_result": {"n_input_tokens": 1000, "n_cache_tokens": 100, "n_output_tokens": 50, "cost_usd": 0.0123456789},
        "verifier_result": None if reward is None else {"rewards": {"reward": reward}},
        "agent_execution": {"started_at": started, "finished_at": started[:-2] + "40"},
        "started_at": started,
        "finished_at": started[:-2] + "59",
        "exception_info": exception,
    }
    (trial / "result.json").write_text(json.dumps(result))
    if agent:
        (trial / "agent" / "detail").mkdir(parents=True)
        (trial / "agent" / "server.log").write_text(server_log)
        if run is not None:
            (trial / "agent" / "detail" / "run.json").write_text(json.dumps(run))
    if judge:
        (trial / "verifier").mkdir()
        (trial / "verifier" / "grading_details.json").write_text(json.dumps({"grading_model": judge}))
    return trial


ROUTED = {"steps": [{"message": "Listed labels"}, None, {"message": "Routed the question to the measure task type"}], "usage": {"call_limit": 16, "stage_at_save": "answer"}}


@pytest.fixture
def job(tmp_path: Path) -> Path:
    job = tmp_path / "job"
    (job).mkdir()
    (job / "lock.json").write_text(json.dumps({"harbor": {"version": "0.24.0"}}))
    write_trial(job, "error-rate__a", "error-rate", 1.0, run=ROUTED)
    write_trial(job, "error-rate__b", "error-rate", 0.0, started="2026-11-20T10:05:00", run=[])
    write_trial(job, "triage__a", "triage", 0.5, started="2026-11-20T09:00:00")
    write_trial(job, "triage__b", "triage", None, agent=False, judge=None, exception={"exception_type": "RuntimeError"})
    return job


CLASSIFIED = {
    "error-rate__b": {"cause": "agent_mistake", "summary": "The agent summed the wrong series."},
    "triage__a": {"cause": "missing_capability", "summary": "  No trace tool could follow the request.  "},
}


def test_a_results_file_records_each_attempt_with_its_cause_and_the_run_summary(job: Path):
    trials, harbor = results.read_jobs([job])
    result = results.build(trials, harbor, "o11y-bench", "v1.1", ["first run"], CLASSIFIED)
    assert {key: result[key] for key in ("schema", "benchmark", "benchmark_version", "harbor_version", "server", "model", "judge", "notes")} == {
        "schema": 1,
        "benchmark": "o11y-bench",
        "benchmark_version": "v1.1",
        "harbor_version": "0.24.0",
        "server": {"version": "0.1.6", "commit": "abc1234"},
        "model": "anthropic/claude-sonnet-5-5",
        "judge": "claude-haiku-5-5@high",
        "notes": ["first run"],
    }
    assert result["settings"] == {
        "investigation_calls": "server default", "investigation_loop": True, "investigation_calls_max": 40, "finding_grounding": "enforce",
        "investigation_brief": "on", "code_mode": "server default", "llm_effort": "server default", "run_max_cost_usd": None, "wall_timeout_sec": None,
    }
    assert (result["started_at"], result["finished_at"]) == ("2026-11-20T09:00:00", "2026-11-20T10:05:59")
    assert result["summary"] == {
        "tasks": 2, "attempts_per_task": 2, "trials": 4, "mean_reward": 0.375, "trials_passed": 1, "tasks_passed_every_attempt": 0,
        "pass_all_attempts": 0.0, "cost_usd": 0.049384, "failures_by_cause": {"adapter_fault": 1, "missing_capability": 1, "agent_mistake": 1},
    }
    error_rate, triage = result["tasks"]
    assert (error_rate["digest"], error_rate["mean_reward"], error_rate["attempts_passed"]) == ("sha-error-rate", 0.5, 1)
    first = error_rate["attempts"][0]
    assert {key: first[key] for key in ("trial", "passed", "cost_usd", "agent_seconds", "trial_seconds", "task_type", "call_limit", "stage_at_save", "failure")} == {
        "trial": "error-rate__a", "passed": True, "cost_usd": 0.012346, "agent_seconds": 40.0, "trial_seconds": 59.0, "task_type": "measure", "call_limit": 16, "stage_at_save": "answer", "failure": None,
    }
    assert error_rate["attempts"][1]["task_type"] is None
    assert [attempt["trial"] for attempt in triage["attempts"]] == ["triage__a", "triage__b"]
    assert triage["attempts"][0]["failure"] == {"cause": "missing_capability", "summary": "No trace tool could follow the request."}
    assert triage["attempts"][1]["failure"] == results.NO_AGENT_OUTPUT
    assert triage["attempts"][1]["error"] == "RuntimeError"


@pytest.mark.parametrize(
    ("classifications", "message"),
    [
        ([], "one JSON object keyed by trial name"),
        ({"nobody": {}}, "classified trials not in the job folders: nobody"),
        ({"error-rate__b": {"cause": "bad luck", "summary": "x"}}, "cause must be one of adapter_fault"),
        ({"error-rate__b": {"cause": "agent_mistake", "summary": "two\nlines"}}, "one sentence on one line"),
        ({**CLASSIFIED, "error-rate__a": CLASSIFIED["triage__a"]}, "passed trials carry a failure: error-rate__a"),
        ({"triage__a": CLASSIFIED["triage__a"]}, r"failures without a cause and a sentence: error-rate \(error-rate__b, reward 0.0\)"),
    ],
)
def test_a_results_file_is_refused_until_every_failure_has_one_valid_cause(job: Path, classifications, message):
    trials, harbor = results.read_jobs([job])
    with pytest.raises(results.ResultsError, match=message):
        results.build(trials, harbor, "o11y-bench", None, [], classifications)


@pytest.mark.parametrize(
    ("change", "message"),
    [
        (lambda job: write_trial(job, "extra__a", "extra", 1.0, kwargs={"llm_effort": "high"}) and write_trial(job, "extra__b", "extra", 1.0), "disagree on the settings"),
        (lambda job: write_trial(job, "extra__a", "extra", 1.0, judge=None), r"without server or judge information: extra__a \(no judge\)"),
        (lambda job: write_trial(job, "extra__a", "extra", 1.0, server_log="{}\n"), r"extra__a \(no server\)"),
        (lambda job: write_trial(job, "extra__a", "extra", 1.0), r"different numbers of attempts: \[1, 2\]"),
    ],
)
def test_a_results_file_is_refused_when_trials_disagree_or_lack_provenance(job: Path, change, message):
    change(job)
    trials, harbor = results.read_jobs([job])
    with pytest.raises(results.ResultsError, match=message):
        results.build(trials, harbor, "o11y-bench", None, [], CLASSIFIED)


def test_job_folders_must_hold_trials_named_once_with_a_complete_result(tmp_path: Path, job: Path):
    with pytest.raises(results.ResultsError, match="is not a job folder"):
        results.read_jobs([tmp_path / "missing"])
    (tmp_path / "empty").mkdir()
    with pytest.raises(results.ResultsError, match="holds no trial folders"):
        results.read_jobs([tmp_path / "empty"])
    with pytest.raises(results.ResultsError, match="appear more than once: error-rate__a"):
        results.read_jobs([job, job])
    (job / "triage__a" / "result.json").write_text("{}")
    with pytest.raises(results.ResultsError, match="triage__a: result.json has no 'config'"):
        results.read_jobs([job])


def test_writing_again_keeps_earlier_classifications_notes_and_version_and_rewrites_the_readme(job: Path, tmp_path: Path, capsys):
    out_dir = tmp_path / "results"
    out_dir.mkdir()
    (out_dir / "README.md").write_text("# Results\n\n## Runs\n\nstale table\n")
    (out_dir / "notes.json").write_text('{"no": "schema"}')
    classified = tmp_path / "classified.json"
    classified.write_text(json.dumps(CLASSIFIED))
    out = out_dir / "o11y-bench-subset.json"
    common = ["write", "--job", str(job), "--benchmark", "o11y-bench", "--out", str(out)]
    assert results.main([*common, "--classifications", str(classified), "--benchmark-version", "v1.1", "--note", "kept"]) == 0
    assert results.main(common) == 0
    written = json.loads(out.read_text())
    assert (written["benchmark_version"], written["notes"], written["summary"]["failures_by_cause"]["agent_mistake"]) == ("v1.1", ["kept"], 1)
    readme = (out_dir / "README.md").read_text()
    assert readme.startswith("# Results\n\n## Runs\n\n| Run | Date | Server |")
    assert readme.endswith("| [o11y-bench-subset.json](o11y-bench-subset.json) | 2026-11-20 | 0.1.6 | anthropic/claude-sonnet-5-5 | 2 | 2 | 0.375 | 1/4 | 0/2 | 0.049 | 1 adapter fault, 1 missing capability, 1 agent mistake |\n")
    assert results.sync_readme(out_dir) is False
    assert capsys.readouterr().out == f"wrote {out}\nwrote {out}\n"


def test_the_results_command_reports_errors_and_rewrites_the_readme_on_request(job: Path, tmp_path: Path, capsys):
    assert results.main(["write", "--job", str(job), "--benchmark", "b", "--out", str(tmp_path / "r.json")]) == 1
    assert capsys.readouterr().err.startswith("error: failures without a cause")
    (tmp_path / "README.md").write_text("no heading\n")
    assert results.main(["readme", "--dir", str(tmp_path)]) == 1
    assert "has no '## Runs' heading" in capsys.readouterr().err
    (tmp_path / "README.md").write_text("## Runs\n")
    assert results.main(["readme", "--dir", str(tmp_path)]) == 0
    assert (tmp_path / "README.md").read_text().count("\n") == 4


@pytest.mark.parametrize(
    ("content", "message"),
    [
        ("{not json", "bad.json is not valid JSON"),
        (json.dumps({"schema": 2}), "bad.json: schema 2 is not 1"),
        (json.dumps({"schema": 1, "benchmark": "b", "summary": {"tasks": 1}}), "bad.json: missing server, model, started_at, tasks, summary.attempts_per_task"),
    ],
)
def test_an_invalid_results_file_is_reported_by_name(tmp_path: Path, content, message):
    (tmp_path / "bad.json").write_text(content)
    with pytest.raises(results.ResultsError, match=message):
        results.load_runs(tmp_path)
