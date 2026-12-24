# Observebase benchmarks

This folder runs Observer, the built-in agent of Observebase, on three public benchmarks:

| Benchmark | What Observer does | How it runs |
| --- | --- | --- |
| [o11y-bench](https://github.com/grafana/o11y-bench) | Answers questions about metrics, logs, traces, and Grafana dashboards. | An agent for the Harbor benchmark runner, on Harbor 0.24.0. |
| [ORCA-bench](https://github.com/ORCA-bench/ORCA-bench) | Writes a root cause report from recorded telemetry. | A Harbor agent on Harbor 0.20.0, with its own environment in `orca/`. |
| [SREGym](https://github.com/SREGym/SREGym) | Diagnoses a fault in a live Kubernetes cluster. | A process that SREGym starts as a registered agent. |

For each task, the adapter starts a throwaway Observebase server and Postgres in Docker, connects the server to the task's data, starts one run, and writes the answer in the form that the benchmark grades.
Then it removes the containers.

The ORCA-bench and SREGym adapters have only run in their unit tests, so check the first real trial by hand.

## Before you begin

For every benchmark, you need Docker and [`uv`](https://docs.astral.sh/uv/).
Run every command in this document from the root of this repository, unless a step says otherwise.

1. Build the server image that you want to test:

   ```sh
   docker build -t observebase-server:local .
   ```

2. To use a real model, save its API key in a file, and point the adapters at the file:

   ```sh
   export OBSERVEBASE_BENCH_LLM_KEY_FILE=KEY_FILE
   ```

Each benchmark also needs a checkout of its own repository:

- **o11y-bench** needs `mise`, which prepares its tasks.
- **ORCA-bench** needs Linux and about 100 GB of free disk on one file system, which holds its snapshot and the job folder.
  It also needs the image of the read-only code server, which gives Observer the source code of the demo shop:

  ```sh
  docker build -f tools/codeserver/Dockerfile -t observebase-codeserver:local .
  ```

- **SREGym** needs `kubectl` and SREGym's `kind` cluster on the same host, with at least 8 vCPUs, 16 GB of memory, and 100 GB of disk.
  On macOS, give the Docker VM at least 16 GB of memory.

## Choose a model

No adapter has a default model, so a run never spends money on a model that you didn't choose.
Pass `--model PROVIDER/MODEL`, for example `anthropic/claude-haiku-5-5`, the cheapest Claude model in the server's price table.
The SREGym adapter uses the model that you give to SREGym.
The adapters send no reasoning effort unless you set `llm_effort`, so the server decides, and it uses `high` for investigations on Anthropic.

The model `replay/replay` replays a fixed answer from `fixtures/`.
It needs no key and costs nothing.
Its answer is wrong on purpose: use it to check that a task runs from start to finish.

## Run an o11y-bench task

Without a model:

```sh
benchmarks/run-o11y.sh O11Y_BENCH_DIR --model replay/replay --task promql-error-rate --attempts 1
```

With a model:

```sh
benchmarks/run-o11y.sh O11Y_BENCH_DIR --model anthropic/claude-haiku-5-5 \
  --task promql-error-rate --attempts 1 \
  --run-max-cost-usd 0.50 --spend-cap-usd 5 --ledger benchmarks/jobs/o11y-spend.jsonl
```

Repeat `--task` for more tasks, or replace it with `--subset` for a fixed set of ten tasks or `--all` for every task.
Without `--attempts`, each task runs three times.

o11y-bench grades each answer with a judge model of its own choice.
The script gives the judge the same API key, so use an Anthropic model.

For dashboard tasks, the adapter makes up to two extra model calls, which write Observer's changes back to Grafana.

## Run an ORCA-bench task

Without a model:

```sh
benchmarks/run-orca-replay.sh ORCA_BENCH_DIR
```

With a model:

```sh
benchmarks/orca/run-orca.sh ORCA_BENCH_DIR --yes \
  -t orca-bench/a56417089b997106 --model anthropic/claude-haiku-5-5 \
  --ak server_image=observebase-server:local \
  --ak run_max_cost_usd=0.50 --ak spend_cap_usd=5 --ak ledger_path=benchmarks/jobs/orca-spend.jsonl \
  --disable-verification --n-concurrent 1 --jobs-dir benchmarks/jobs
```

To run the fixed set of ten tasks, replace `-t orca-bench/a56417089b997106` with `-d orca-bench/orca-bench --subset`.

Both commands turn grading off, because ORCA-bench's judge needs an OpenAI key.
To score a saved report, use `harbor-template/tests/check_prediction.py` in the ORCA-bench checkout.
A score from another judge isn't comparable with published scores.

## Run a SREGym problem

SREGym starts the adapter, so first write a registry file that tells SREGym how to start it:

```sh
uv run --locked --project benchmarks python -m observebase_bench.sregym registry \
  --out /tmp/observebase-agents.yaml -- \
  --without-kubectl --run-max-cost-usd 0.50 \
  --spend-cap-usd 5 --ledger-path "$PWD/benchmarks/jobs/sregym-spend.jsonl"
export SREGYM_AGENT_REGISTRY=/tmp/observebase-agents.yaml
```

To run without a model, replace everything after `--without-kubectl` with `--model replay/replay`.
SREGym's judge is still a model call.

Then start a problem from the SREGym checkout:

```sh
uv run main.py --problem network_policy_block --agent observebase \
  --stages diagnosis --internet-access open \
  --model anthropic/claude-haiku-5-5 --judge-model JUDGE_MODEL --n-attempts 1
```

`--stages diagnosis` is required, because the adapter never repairs the fault.
To list a fixed set of ten problems, run `uv run --locked --project benchmarks python -m observebase_bench.sregym subset`.

In 0.1, Observer diagnoses SREGym problems from metrics and logs only, because the server refuses tools that aren't marked read-only in an investigation, and SREGym doesn't mark its `kubectl` tool.
Without `--without-kubectl`, the adapter stops before it starts a run.

## Control the cost

Set both limits for every run with a real model:

| Limit | What it does |
| --- | --- |
| `run_max_cost_usd` | The server stops a run when its cost reaches this amount. The server doesn't start if it has no price for the model. |
| `spend_cap_usd` with `ledger_path` | Each trial adds its cost to the ledger file. A new trial fails when the total in the file has reached the cap. |

The cap doesn't stop trials that are already running, so a job can exceed it by the cost of the trials that run at the same time.
The ledger also counts earlier jobs, so use a new file for each budget.
It doesn't include what a judge costs, and it counts a run without a known price as zero.

Measure one task before you start a set.

## Read the output

Harbor writes each trial to `benchmarks/jobs/JOB/TRIAL/agent/`.
SREGym uses the attempt's folder in its own `results/` folder.

| File | Content |
| --- | --- |
| `trajectory.json` | The question, each tool call, the answer, the tokens, and the cost. |
| `run.json` | The run as the API returned it. For o11y-bench, it's in `detail/`, because the grader reads every JSON file beside `trajectory.json` as a trajectory. |
| `server.log` | The log of the throwaway server. |
| `report.md` | ORCA-bench only: the report. |
| `diagnosis.txt`, `submission.json` | SREGym only: the diagnosis and SREGym's reply. |
| `notes.txt` | ORCA-bench and SREGym only: the settings and data sources of the run. |

If Harbor crashes, remove the containers that it left behind:

```sh
docker ps -aq --filter label=observebase-bench | xargs -r docker rm -f
```

## Change the settings of a run

Pass a Harbor option as `--ak NAME=VALUE`, and a SREGym option as a flag in the registry command, such as `--llm-effort`.
`run-o11y.sh` accepts only the options in its usage text, so call `harbor run` directly for the others.

The most useful options are `server_image`, `llm_effort`, `investigation_calls`, `code_mode`, and `wall_timeout_sec`.
ORCA-bench also has `code_context=off`, which hides the source code from Observer.
The `Options` class of each adapter lists them all.

## Record a result

Only o11y-bench jobs can be recorded.

1. Read each failed trial, and write its cause to a JSON file.
   The cause is `adapter_fault`, `missing_capability`, or `agent_mistake`:

   ```json
   {"TRIAL": {"cause": "agent_mistake", "summary": "One sentence without text from the benchmark."}}
   ```

2. Write the result:

   ```sh
   uv run --locked --project benchmarks python -m observebase_bench.results write \
     --job benchmarks/jobs/JOB --benchmark o11y-bench --benchmark-version O11Y_BENCH_COMMIT \
     --classifications CAUSES_FILE --out benchmarks/results/o11y-bench-SCOPE-DATE.json
   ```

The command also updates the table in [`results/README.md`](results/README.md).
It refuses a job with an unexplained failure, or with trials that used different settings, models, or server builds.

## Add a benchmark

1. Add a module to `observebase_bench/`.
   Reuse `server.Stack` for the containers, `adapter.RunOptions` for the options, `adapter.run_to_end` for the run, and `atif.build_trajectory` for the output.
2. Add a replay answer to `fixtures/`, so that a task can run without a model.
3. Add tests that use no Docker, network, or model, and run them with `make test-benchmarks`.
   Add each new API route or field to `tests/test_server_contract.py`, which checks it against the API description.
4. Give each new dependency a reason in `dependencies.yaml`.

## Licenses

o11y-bench is licensed under AGPL-3.0, and SREGym under MIT.
ORCA-bench's code is licensed under Apache-2.0, and its dataset under CC BY 4.0.
The adapters read tasks at run time.
Don't copy code, prompts, problems, or grading rules from a benchmark into this repository.
