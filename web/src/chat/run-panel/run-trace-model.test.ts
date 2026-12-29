import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import type { components } from "@/api/schema.gen"
import { fixture, type Partially } from "@/test/api-fixtures"
import { must } from "@/test/must"
import { request } from "@/test/thread-fixtures"

import {
  codeGroupMetaText,
  evidenceNumber,
  evidenceRows,
  evidenceStepIndex,
  modelEffortText,
  stepBar,
  stepIconKind,
  rerunWindow,
  runRange,
  runWindowText,
  runStateWord,
  runSubline,
  runFacts,
  stepCallBlocks,
  stepCallCutText,
  stepDurationText,
  stepMetaText,
  stepResultText,
  tokenText,
  shownRunTabs,
  traceRows,
  type CodeGroup,
} from "./run-trace-model"

function step(patch: Partially<components["schemas"]["AgentStep"]> = {}) {
  return fixture(componentSchemas.AgentStep, {
    tool: "query_range",
    status: "ok",
    message: "Queried checkout 5xx rate",
    ...patch,
  })
}

function query(patch: Partially<components["schemas"]["AgentStepQuery"]> = {}) {
  return fixture(componentSchemas.AgentStepQuery, {
    datasource_name: "Prometheus",
    text: "rate(http_requests_total[5m])",
    rows: 0,
    series: 0,
    points: 31,
    empty: false,
    ...patch,
  })
}

describe("runStateWord", () => {
  it("names each state", () => {
    expect(runStateWord({ state: "succeeded" })).toEqual({
      word: "Done",
      tone: "ok",
    })
    expect(runStateWord({ state: "running" }).word).toBe("Working")
    expect(runStateWord({ state: "queued" }).word).toBe("Working")
    expect(runStateWord({ state: "input_required" })).toEqual({
      word: "Waiting for an answer",
      tone: "warning",
    })
    expect(runStateWord({ state: "failed" }).word).toBe("Failed")
    expect(runStateWord({ state: "canceled" }).word).toBe("Stopped")
  })
})

describe("runSubline", () => {
  it("names the kind, the agent and the clock times", () => {
    expect(
      runSubline(
        request({
          started_at: "2026-12-09T13:52:00Z",
          finished_at: "2026-12-09T13:54:30Z",
        })
      )
    ).toBe("Investigation by Observer, 13:52 to 13:54")
  })

  it("says started while the run works and names an assigned agent", () => {
    expect(
      runSubline(
        request({
          started_at: "2026-12-09T13:52:00Z",
          finished_at: null,
          assigned_to: { kind: "a2a", id: "a1", name: "Pager" },
        })
      )
    ).toBe("Investigation by Pager, started 13:52")
  })

  it("does not call a failed question a build", () => {
    expect(
      runSubline(
        request({
          kind: "build",
          state: "failed",
          build: null,
          started_at: "2026-12-09T13:52:00Z",
          finished_at: "2026-12-09T13:54:30Z",
        })
      )
    ).toBe("Run by Observer, 13:52 to 13:54")
  })

  it("names the custom agent that ran it", () => {
    expect(
      runSubline(
        request({
          started_at: null,
          finished_at: null,
          scope: { custom_agent: { id: "a1", name: "Checkout watcher" } },
        })
      )
    ).toBe("Investigation by Checkout watcher")
  })

  it("drops the times of a run that has not started", () => {
    expect(runSubline(request({ started_at: null, finished_at: null }))).toBe(
      "Investigation by Observer"
    )
  })
})

describe("tokenText", () => {
  it("abbreviates thousands and millions", () => {
    expect(tokenText({ input_tokens: 40_000, output_tokens: 1_234 })).toBe(
      "41.2k tokens"
    )
    expect(tokenText({ input_tokens: 600, output_tokens: 212 })).toBe(
      "812 tokens"
    )
    expect(tokenText({ input_tokens: 1, output_tokens: 0 })).toBe("1 token")
    expect(tokenText({ input_tokens: 999_990, output_tokens: 0 })).toBe(
      "1.0M tokens"
    )
    expect(tokenText({ input_tokens: 2_400_000, output_tokens: 0 })).toBe(
      "2.4M tokens"
    )
  })

  it("has nothing for a run without usage", () => {
    expect(tokenText(null)).toBeNull()
  })
})

describe("stepDurationText", () => {
  it("shows tenths under ten seconds, seconds under a minute, then minutes", () => {
    expect(stepDurationText(0)).toBe("")
    expect(stepDurationText(49)).toBe("")
    expect(stepDurationText(50)).toBe("0.1 s")
    expect(stepDurationText(400)).toBe("0.4 s")
    expect(stepDurationText(2100)).toBe("2.1 s")
    expect(stepDurationText(38_000)).toBe("38 s")
    expect(stepDurationText(59_700)).toBe("1 min")
    expect(stepDurationText(64_000)).toBe("1 min 4 s")
  })
})

describe("step text", () => {
  it("builds the result from the query", () => {
    expect(stepResultText(step())).toBeNull()
    expect(stepResultText(step({ query: query() }))).toBe("31 points")
    expect(stepResultText(step({ query: query({ rows: 12 }) }))).toBe("12 rows")
    expect(
      stepResultText(step({ query: query({ series: 1, points: 31 }) }))
    ).toBe("1 series, 31 points")
    expect(stepResultText(step({ query: query({ empty: true }) }))).toBe(
      "no data"
    )
  })

  it("joins tool, source, result and evidence", () => {
    expect(
      stepMetaText(
        step({
          source: "Prometheus",
          query: query({ evidence_id: "evidence-2" }),
        })
      )
    ).toBe("Prometheus · 31 points · evidence 2")
    expect(stepMetaText(step())).toBe("")
  })

  it("numbers an evidence id", () => {
    expect(evidenceNumber("evidence-4")).toBe("4")
    expect(evidenceNumber("custom")).toBe("custom")
  })
})

describe("runFacts", () => {
  const values = (...args: Parameters<typeof runFacts>) =>
    Object.fromEntries(
      runFacts(...args).map(({ label, value }) => [label, value])
    )

  it("lists the time, cost, model, confidence, window and what was checked", () => {
    const facts = values(
      request({
        started_at: "2026-12-09T13:52:00Z",
        finished_at: "2026-12-09T13:54:00Z",
        model: "sonnet",
        effort: "high",
        usage: fixture(componentSchemas.AgentUsage, {
          input_tokens: 40_000,
          output_tokens: 1_200,
          cost_usd: 0.38,
        }),
        finding: {
          ...must(request().finding),
          confidence: "medium",
          checked: ["prom", "gone"],
          not_checked: [
            fixture(componentSchemas.FindingNotChecked, {
              name: "Loki",
              datasource: null,
            }),
          ],
        },
      }),
      [],
      new Map([["prom", "Prometheus"]])
    )
    expect(facts.Window).toMatch(/ to /)
    expect({ ...facts, Window: "" }).toEqual({
      Time: "2 min, 1 step",
      Cost: "$0.38, 41.2k tokens",
      Model: "sonnet, High",
      Confidence: "Medium",
      Window: "",
      Checked: "Prometheus, gone",
      "Not checked": "Loki",
    })
  })

  it("leaves out what is not known", () => {
    expect(
      values(
        request({
          model: null,
          usage: null,
          from: null,
          to: null,
          finished_at: null,
          finding: null,
        })
      )
    ).toEqual({ Time: "1 step" })
  })

  it("names the state of a run that did not finish", () => {
    expect(values(request({ state: "failed" })).State).toBe("Failed")
    expect(values(request({ state: "canceled" })).State).toBe("Stopped")
  })
})

describe("modelEffortText", () => {
  it("falls back to the usage model", () => {
    const usage = fixture(componentSchemas.AgentUsage, {
      model: "haiku",
      effort: "low",
    })
    expect(modelEffortText(request({ model: null, effort: null, usage }))).toBe(
      "haiku, Low"
    )
    expect(modelEffortText(request({ model: null, usage: null }))).toBeNull()
  })

  it("names a catalogue model by its label", () => {
    const models = [
      {
        id: "claude-sonnet-5-5",
        model: "claude-sonnet-5-5",
        label: "Sonnet 5.5",
        environment: true,
      },
    ]
    expect(
      modelEffortText(
        request({ model: "claude-sonnet-5-5", effort: "high" }),
        models
      )
    ).toBe("Sonnet 5.5, High")
  })
})

describe("runWindowText", () => {
  it("takes the answer's window when the run has none", () => {
    expect(
      runWindowText(request({ from: null, to: null, finding: null }))
    ).toBeNull()
    expect(
      runWindowText(
        request({
          from: null,
          to: null,
          finding: fixture(componentSchemas.Finding, {
            from: "2026-12-09T13:30:00Z",
            to: "2026-12-09T14:00:00Z",
            as_of: null,
          }),
        })
      )
    ).toMatch(/ to /)
  })
})

describe("evidence and steps", () => {
  const steps = [
    step({ message: "first", query: query({ evidence_id: "evidence-1" }) }),
    step({ message: "retry", status: "error" }),
    step({ message: "second", query: query({ evidence_id: "evidence-2" }) }),
  ]

  it("finds the producing step of an evidence item", () => {
    expect(evidenceStepIndex(steps, "evidence-2")).toBe(2)
    expect(evidenceStepIndex(steps, "evidence-9")).toBeNull()
  })

  it("prefers the last successful read of an evidence id", () => {
    const again = [
      ...steps,
      step({
        message: "failed",
        status: "error",
        query: query({ evidence_id: "evidence-1" }),
      }),
      step({ message: "again", query: query({ evidence_id: "evidence-1" }) }),
    ]
    expect(evidenceStepIndex(again, "evidence-1")).toBe(4)
  })

  it("lists every evidence item with its producing step", () => {
    const run = request({
      steps,
      finding: {
        ...must(request().finding),
        evidence: [
          { id: "evidence-1", title: "5xx rate" },
          { id: "evidence-2", title: "latency" },
          { id: "evidence-3", title: "uncited" },
        ],
        claims: [
          { text: "a", figures: [], evidence: ["evidence-1"], inferred: false },
          {
            text: "b",
            figures: [],
            evidence: ["evidence-2", "evidence-7"],
            inferred: false,
          },
        ],
      },
    })
    expect(
      evidenceRows(run.finding, run.steps).map((row) => [
        row.item.label,
        row.stepIndex,
        row.stepMessage,
      ])
    ).toEqual([
      ["E1", 0, "first"],
      ["E2", 2, "second"],
      ["E3", null, null],
    ])
  })

  it("marks evidence with no producing step", () => {
    const run = request({ steps: [] })
    expect(evidenceRows(run.finding, run.steps)).toEqual([
      expect.objectContaining({ stepIndex: null, stepMessage: null }),
    ])
  })

  it("has nothing without a finding", () => {
    expect(evidenceRows(null, [])).toEqual([])
  })
})

describe("stepCallBlocks", () => {
  it("shows nothing for a step that kept no call", () => {
    expect(stepCallBlocks(step())).toEqual([])
    expect(stepCallBlocks(step({ input: "", output: "" }))).toEqual([])
  })

  it("pretty-prints the input and keeps the output as the tool sent it", () => {
    const blocks = stepCallBlocks(
      step({
        input:
          '{"query":"rate(x[5m]) > 1","opts":{"a":[1,2],"empty":{},"none":[]},"text":"say \\"hi\\", {ok}: [x]"}',
        output: '{"series":3}',
      })
    )
    expect(blocks).toEqual([
      {
        label: "Input",
        text: [
          "{",
          '  "query": "rate(x[5m]) > 1",',
          '  "opts": {',
          '    "a": [',
          "      1,",
          "      2",
          "    ],",
          '    "empty": {},',
          '    "none": []',
          "  },",
          '  "text": "say \\"hi\\", {ok}: [x]"',
          "}",
        ].join("\n"),
        cut: false,
      },
      { label: "Output", text: '{"series":3}', cut: false },
    ])
  })

  it("indents what is left of a cut input and says where both were cut", () => {
    const blocks = stepCallBlocks(
      step({
        input: '{"panels":[{"id":"p1","title":"La',
        input_truncated: true,
        output: "plain text answer",
        output_truncated: true,
      })
    )
    expect(blocks.map((b) => [b.label, b.text, b.cut])).toEqual([
      [
        "Input",
        '{\n  "panels": [\n    {\n      "id": "p1",\n      "title": "La',
        true,
      ],
      ["Output", "plain text answer", true],
    ])
    expect(stepCallCutText).toBe("Cut at 4 KB")
  })

  it("leaves an input that is not JSON as it came", () => {
    expect(must(stepCallBlocks(step({ input: "a, b: c" }))[0]).text).toBe(
      "a, b: c"
    )
  })
})

describe("shownRunTabs", () => {
  it("shows Hypotheses only when the run kept some", () => {
    expect(shownRunTabs(0)).toEqual(["trace", "evidence"])
    expect(shownRunTabs(2)).toEqual(["trace", "hypotheses", "evidence"])
  })
})

describe("traceRows", () => {
  const a = "0b5c8a52-3f1e-4c7a-9d2b-6e8f1a2b3c4d"
  const b = "6f1d2c3b-4a5e-4f60-8172-93a4b5c6d7e8"
  const read = (
    code_run: string | undefined,
    at: string,
    duration_ms: number,
    status: "ok" | "error" = "ok"
  ) =>
    step({
      at,
      duration_ms,
      status,
      ...(code_run === undefined ? {} : { code_run }),
    })

  function shape(rows: ReturnType<typeof traceRows>) {
    return rows.map((row) =>
      row.kind === "step" ? row.index : row.steps.map((s) => s.index)
    )
  }

  it("folds consecutive steps of one program into a group and keeps every index", () => {
    const rows = traceRows([
      read(undefined, "2026-12-09T13:52:00Z", 100),
      read(a, "2026-12-09T13:52:01Z", 400),
      read(a, "2026-12-09T13:52:01.200Z", 1000, "error"),
      read(a, "2026-12-09T13:52:02.500Z", 300),
      read(undefined, "2026-12-09T13:52:04Z", 100),
      read(b, "2026-12-09T13:52:05Z", 50),
      read(a, "2026-12-09T13:52:06Z", 50),
    ])
    expect(shape(rows)).toEqual([0, [1, 2, 3], 4, [5], [6]])
    expect(rows[1]).toMatchObject({
      kind: "code",
      durationMs: 1800,
      failed: true,
    })
    expect(rows[3]).toMatchObject({
      kind: "code",
      durationMs: 50,
      failed: false,
    })
  })

  it("gives two separated runs of the same program their own keys", () => {
    const rows = traceRows([
      read(a, "2026-12-09T13:52:00Z", 10),
      read(undefined, "2026-12-09T13:52:01Z", 10),
      read(a, "2026-12-09T13:52:02Z", 10),
    ])
    const keys = rows.flatMap((row) => (row.kind === "code" ? [row.key] : []))
    expect(keys).toHaveLength(2)
    expect(new Set(keys).size).toBe(2)
  })

  it("leaves steps without a code run as they are", () => {
    const steps = [step(), step({ code_run: "" })]
    expect(traceRows(steps)).toEqual([
      { kind: "step", step: steps[0], index: 0 },
      { kind: "step", step: steps[1], index: 1 },
    ])
    expect(traceRows([])).toEqual([])
  })

  it("sums the durations when a step's time cannot be read", () => {
    const rows = traceRows([read(a, "soon", 200), read(a, "later", 300)])
    expect(rows[0]).toMatchObject({ kind: "code", durationMs: 500 })
  })
})

describe("codeGroupMetaText", () => {
  const group = (statuses: ("ok" | "error")[]): CodeGroup => ({
    kind: "code",
    key: "k",
    steps: statuses.map((status, index) => ({ step: step({ status }), index })),
    durationMs: 0,
    failed: statuses.includes("error"),
  })

  it("counts the reads and the failed ones", () => {
    expect(codeGroupMetaText(group(["ok"]))).toBe("run_code · 1 read")
    expect(codeGroupMetaText(group(["ok", "error", "error"]))).toBe(
      "run_code · 3 reads · 2 failed"
    )
  })
})

describe("stepIconKind", () => {
  it("draws a step by what it did", () => {
    expect(stepIconKind(step({ status: "error" }), "metrics")).toBe("failed")
    expect(
      stepIconKind(step({ phase: "save", tool: "save_answer" }), null)
    ).toBe("answer")
    expect(stepIconKind(step({ phase: "stage", tool: "agent" }), null)).toBe(
      "reasoning"
    )
    expect(stepIconKind(step({ tool: "query_range" }), "metrics")).toBe(
      "metrics"
    )
    expect(stepIconKind(step({ tool: "trace_slow_path" }), null)).toBe("traces")
    expect(stepIconKind(step({ tool: "log_patterns" }), null)).toBe("logs")
    expect(stepIconKind(step({ tool: "list_annotations" }), null)).toBe("read")
  })
})

describe("stepBar", () => {
  const run = {
    started_at: "2026-12-09T13:52:00Z",
    finished_at: "2026-12-09T13:52:10Z",
  }

  it("places a step on the run's timeline", () => {
    expect(
      stepBar(step({ at: "2026-12-09T13:52:05Z", duration_ms: 2000 }), run, 0)
    ).toEqual({ left: 30, width: 20 })
  })

  it("keeps a short step visible inside the bar", () => {
    expect(
      stepBar(step({ at: "2026-12-09T13:52:10Z", duration_ms: 0 }), run, 0)
    ).toEqual({ left: 98, width: 2 })
  })

  it("draws nothing for a run that has not started", () => {
    expect(
      stepBar(step(), { started_at: null, finished_at: null }, 0)
    ).toBeNull()
  })
})

describe("rerunWindow", () => {
  it("repeats the run's window, else its answer's", () => {
    const finding = fixture(componentSchemas.Finding, {
      from: "2026-12-09T13:30:00Z",
      to: "2026-12-09T14:00:00Z",
    })
    expect(
      rerunWindow(request({ from: null, to: null, scope: null, finding }))
    ).toEqual({
      label: "",
      from: String(Date.parse("2026-12-09T13:30:00Z")),
      to: String(Date.parse("2026-12-09T14:00:00Z")),
    })
    expect(
      rerunWindow(request({ from: null, to: null, scope: null, finding: null }))
    ).toBeNull()
  })
})

describe("runSubline", () => {
  it("calls a build that answered an ask", () => {
    expect(
      runSubline(request({ kind: "build", result_kind: "answer" }))
    ).toMatch(/^Ask by /)
  })
})

describe("runRange", () => {
  it("takes the run's window, else its answer's", () => {
    const finding = fixture(componentSchemas.Finding, {
      from: "2026-12-09T13:30:00Z",
      to: "2026-12-09T14:00:00Z",
    })
    expect(runRange(request({ from: null, to: null, finding }))).toEqual({
      from: "2026-12-09T13:30:00Z",
      to: "2026-12-09T14:00:00Z",
    })
    expect(
      runRange(
        request({
          from: "2026-12-09T13:00:00Z",
          to: "2026-12-09T13:10:00Z",
          finding,
        })
      )
    ).toEqual({ from: "2026-12-09T13:00:00Z", to: "2026-12-09T13:10:00Z" })
  })
})
