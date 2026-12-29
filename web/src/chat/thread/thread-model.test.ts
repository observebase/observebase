import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { chatMessage } from "@/test/chat-messages"
import type { ObservebaseRequest } from "@/observebase/queries"

import {
  answeredRun,
  answeringAgent,
  answerLineText,
  costText,
  modelLabel,
  liveLineText,
  queuedLineText,
  repliesBesideRunCard,
  runAuthorName,
  replyRunStatus,
  runCardAfter,
  runCardId,
  runAtText,
  sharedRepliesBesideRunCard,
  runCardMeta,
  tabAriaLabel,
  tabCounts,
  threadActions,
  threadStatusLine,
  threadTitle,
  threadWorking,
} from "./thread-model"
import { runQuestion } from "@/test/run-question"

function request(patch: Partial<ObservebaseRequest> = {}): ObservebaseRequest {
  return fixture(componentSchemas.AgentRequest, {
    id: "r1",
    state: "succeeded",
    kind: "investigate",
    started_at: "2026-12-09T13:41:00Z",
    finished_at: "2026-12-09T13:43:10Z",
    steps: [],
    usage: null,
    allowed_actions: [],
    can_cancel: false,
    finding: null,
    model: null,
    effort: null,
    ...patch,
  })
}

function root(resolvedAt: string | null = null) {
  return chatMessage({
    id: "m1",
    created_at: "2026-12-09T13:41:00Z",
    run: { id: "r1", kind: "investigate", state: "succeeded" },
    thread: {
      replies: 2,
      last_reply_at: null,
      resolved_at: resolvedAt,
      queued_turn: null,
      question: null,
      digest: {
        v: 1,
        root: "Why did checkout 5xx jump?",
        run: { id: "r1", state: "succeeded", result_kind: "answer" },
        answer: { title: "payment timed out after its deploy" },
      },
    },
  })
}

describe("thread model", () => {
  it("names the run time, kind and outcome in the status line", () => {
    const line = threadStatusLine(root(), request())
    expect(line).toMatch(/^Run at \d\d:\d\d · Investigation · Finding$/)
    expect(runAtText(root(), request())).toMatch(/^Run at \d\d:\d\d$/)
  })

  it("calls a thread without a run a thread, not a run", () => {
    const comment = chatMessage({
      id: "m2",
      created_at: "2026-12-09T13:41:00Z",
      run: null,
    })
    expect(runAtText(comment, undefined)).toMatch(/^Thread at \d\d:\d\d$/)
    expect(threadStatusLine(comment, undefined)).toMatch(/^Thread at/)
    expect(runAtText(root(), undefined)).toMatch(/^Run at/)
  })

  it("shows the step instead of the outcome while the run works", () => {
    const working = request({
      state: "running",
      steps: [],
      usage: fixture(componentSchemas.AgentUsage, { call_limit: 8 }),
    })
    expect(threadStatusLine(root(), working)).toMatch(
      /· Investigation · step 0$/
    )
    expect(threadWorking(working)).toBe(true)
    expect(threadWorking(request())).toBe(false)
  })

  it("titles the thread by its answer", () => {
    expect(threadTitle(root(), undefined)).toBe(
      "payment timed out after its deploy"
    )
  })

  it("summarises a finished run's steps, time, cost and model", () => {
    const done = request({
      steps: [
        fixture(componentSchemas.AgentStep, { status: "ok" }),
        fixture(componentSchemas.AgentStep, { status: "ok" }),
      ],
      usage: fixture(componentSchemas.AgentUsage, { cost_usd: 0.384 }),
      model: "Sonnet 5.5",
      effort: "High",
    })
    expect(runCardMeta(done)).toBe(
      "2 steps · 2 min 10 s · $0.38 · Sonnet 5.5, High"
    )
  })

  it("offers Stop while running and Resolve and Re-run when done", () => {
    const working = request({ state: "running", can_cancel: true })
    expect(threadActions(root(), working, undefined)).toEqual({
      stop: true,
      resolve: false,
      reopen: false,
      rerun: false,
    })
    const done = request({ allowed_actions: ["rerun"] })
    expect(threadActions(root(), done, undefined)).toEqual({
      stop: false,
      resolve: true,
      reopen: false,
      rerun: true,
    })
    expect(
      threadActions(root("2026-12-09T14:00:00Z"), done, undefined).reopen
    ).toBe(true)
    expect(threadActions(root(), done, undefined).resolve).toBe(true)
  })

  it("does not offer Resolve on a message with no reply and no run", () => {
    const quiet = chatMessage({ id: "m1", thread: null })
    expect(threadActions(quiet, undefined, undefined).resolve).toBe(false)
  })

  it("offers Resolve and Reopen in a shared thread only when the thread allows them", () => {
    const done = request()
    expect(
      threadActions(root(), done, { allowed_actions: ["reply"] }).resolve
    ).toBe(false)
    expect(
      threadActions(root(), done, { allowed_actions: ["reply", "resolve"] })
        .resolve
    ).toBe(true)
    expect(
      threadActions(root("2026-12-09T14:00:00Z"), done, {
        allowed_actions: ["reply"],
      }).reopen
    ).toBe(false)
  })

  it("counts the replies, the steps and the evidence", () => {
    const traced = request({
      steps: [fixture(componentSchemas.AgentStep, { message: "Read" })],
    })
    expect(tabCounts(2, request(), traced)).toEqual({
      thread: 2,
      trace: 1,
      evidence: 0,
    })
    expect(tabCounts(0, undefined, undefined).trace).toBe(0)
    expect(queuedLineText).toBe("Queued: starts when this step ends")
  })

  it("reads a reply's run status when it still waits or works", () => {
    expect(replyRunStatus({ run: { status: "queued" } })).toBe("queued")
    expect(replyRunStatus({ run: { status: "running" } })).toBe("running")
    expect(replyRunStatus({ run: { status: "succeeded" } })).toBeNull()
    expect(replyRunStatus({ run: null })).toBeNull()
    expect(replyRunStatus({})).toBeNull()
  })

  it("names a tab with its count for a screen reader", () => {
    expect(tabAriaLabel("Thread", "thread", 3)).toBe("Thread, 3 replies")
    expect(tabAriaLabel("Thread", "thread", 1)).toBe("Thread, 1 reply")
    expect(tabAriaLabel("Evidence", "evidence", 2)).toBe("Evidence, 2 items")
    expect(tabAriaLabel("Evidence", "evidence", 0)).toBe("Evidence")
    expect(tabAriaLabel("Trace", "trace", 0)).toBe("Trace")
    expect(tabAriaLabel("Trace", "trace", 2)).toBe("Trace, 2 steps")
  })

  it("leaves out the reply that carries the thread's own run and counts the rest", () => {
    const human = chatMessage({ id: "m2", body: "Rolled payment back" })
    const ownRun = chatMessage({
      id: "m3",
      kind: "run",
      run: { id: "r1", kind: "investigate", state: "succeeded" },
    })
    const followUp = chatMessage({
      id: "m4",
      kind: "run",
      run: { id: "r2", kind: "ask", state: "succeeded" },
    })
    expect(repliesBesideRunCard([human, ownRun, followUp], 5, "r1")).toEqual({
      messages: [human, followUp],
      total: 4,
    })
    expect(repliesBesideRunCard([human, ownRun], 0, "r1")).toEqual({
      messages: [human],
      total: 1,
    })
    expect(repliesBesideRunCard([human, ownRun], 2, null)).toEqual({
      messages: [human, ownRun],
      total: 2,
    })
  })
})

function step(patch: Record<string, unknown> = {}) {
  return fixture(componentSchemas.AgentStep, {
    at: "2026-12-09T13:41:05Z",
    attempt: 1,
    phase: "query",
    tool: "query_range",
    status: "ok",
    message: "Read checkout p99",
    duration_ms: 2100,
    ...patch,
  })
}

const query = {
  datasource_uid: "prom",
  datasource_name: "Prometheus prod",
  text: "up",
  rows: 0,
  series: 1,
  points: 31,
  empty: false,
}

const sonnet = {
  id: "anthropic/claude-sonnet-5-5",
  model: "claude-sonnet-5-5",
  label: "Sonnet 5.5",
  environment: true,
}

describe("runAuthorName", () => {
  it("names the outside agent, then the custom agent that was woken, then Observer", () => {
    expect(runAuthorName("Codex", "Checkout watcher")).toBe("Codex")
    expect(runAuthorName(null, "Checkout watcher")).toBe("Checkout watcher")
    expect(runAuthorName(undefined, null)).toBe("Observer")
  })
})

describe("costText", () => {
  const costing = (cost_usd: number) =>
    request({ usage: fixture(componentSchemas.AgentUsage, { cost_usd }) })

  it("says under a cent for a run that cost less than one", () => {
    expect(costText(costing(0.004))).toBe("<$0.01")
    expect(costText(costing(0))).toBe("$0.00")
    expect(costText(costing(0.384))).toBe("$0.38")
    expect(costText(request())).toBeNull()
  })
})

describe("modelLabel", () => {
  it("names a model by its catalogue label, by id or by its bare name", () => {
    expect(modelLabel("anthropic/claude-sonnet-5-5", [sonnet])).toBe(
      "Sonnet 5.5"
    )
    expect(modelLabel("claude-sonnet-5-5", [sonnet])).toBe("Sonnet 5.5")
  })

  it("keeps the id for a model the catalogue does not list or a provider's bare name", () => {
    expect(modelLabel("claude-haiku-5-5", [sonnet])).toBe("claude-haiku-5-5")
    expect(
      modelLabel("claude-sonnet-5-5", [{ ...sonnet, environment: false }])
    ).toBe("claude-sonnet-5-5")
    expect(modelLabel("x", [{ ...sonnet, id: "x", label: "" }])).toBe("x")
  })
})

describe("answerLineText", () => {
  it("says how an ask answered and how many queries it ran", () => {
    const asked = request({
      kind: "build",
      started_at: "2026-12-09T13:51:00Z",
      finished_at: "2026-12-09T13:51:09Z",
      steps: [
        step({ source: "Prometheus prod", query }),
        step({ source: "Prometheus prod", query }),
        step({ phase: "save", tool: "save_answer" }),
      ],
      model: "claude-sonnet-5-5",
      effort: "high",
      usage: fixture(componentSchemas.AgentUsage, { cost_usd: 0.04 }),
    })
    expect(answerLineText("ask", asked)).toBe("Answered in 9 s · 2 queries")
  })

  it("says a build that ended in an answer answered", () => {
    const answered = request({
      kind: "build",
      result_kind: "answer",
      steps: [step({ query })],
    })
    expect(answerLineText("build", answered)).toBe(
      "Answered in 2 min 10 s · 1 query"
    )
    expect(answerLineText("build", request({ result_kind: "version" }))).toBe(
      "Built in 2 min 10 s · 0 steps"
    )
  })

  it("still says answered once the answer is saved as an observation", () => {
    const saved = request({
      kind: "build",
      result_kind: "observation",
      steps: [step({ query })],
    })
    expect(answerLineText("build", saved)).toBe(
      "Answered in 2 min 10 s · 1 query"
    )
  })

  it("counts steps for an investigation", () => {
    const steps = [
      step({ source: "Prometheus prod" }),
      step({ source: "ClickHouse logs" }),
      step({ source: "Jaeger" }),
    ]
    expect(answerLineText("investigate", request({ steps }))).toBe(
      "Investigated for 2 min 10 s · 3 steps"
    )
  })

  it("counts steps for an ask that ran no query", () => {
    expect(answerLineText("ask", request({ steps: [step()] }))).toBe(
      "Answered in 2 min 10 s · 1 step"
    )
  })

  it("says a run failed or was stopped", () => {
    expect(answerLineText("ask", request({ state: "failed" }))).toBe(
      "Failed after 2 min 10 s · 0 steps"
    )
    expect(answerLineText("investigate", request({ state: "canceled" }))).toBe(
      "Stopped after 2 min 10 s · 0 steps"
    )
  })

  it("names who stopped a run only when it was not the requester", () => {
    const canceled = request({ state: "canceled" })
    const admin = { ...canceled.requested_by, id: "admin-1", name: "Ishan" }
    expect(
      answerLineText("investigate", { ...canceled, canceled_by: admin })
    ).toBe("Stopped by Ishan after 2 min 10 s · 0 steps")
    expect(
      answerLineText("investigate", {
        ...canceled,
        canceled_by: canceled.requested_by,
      })
    ).toBe("Stopped after 2 min 10 s · 0 steps")
  })

  it("leaves out the time a run has not recorded", () => {
    expect(
      answerLineText("revise", request({ finished_at: null, steps: [step()] }))
    ).toBe("Built · 1 step")
  })
})

describe("liveLineText", () => {
  it("shows the latest step that worked, else the live text, else Thinking", () => {
    expect(liveLineText(request({ live_text: "Reading traces" }))).toBe(
      "Reading traces"
    )
    expect(liveLineText(request({ live_text: " ", steps: [step()] }))).toBe(
      "Read checkout p99"
    )
    expect(
      liveLineText(
        request({
          live_text: "Reading traces",
          steps: [step(), step({ status: "error", message: "Refused" })],
        })
      )
    ).toBe("Read checkout p99")
    expect(liveLineText(request({ live_text: null }))).toBe("Thinking")
    expect(liveLineText(request({ state: "canceling", steps: [step()] }))).toBe(
      "Stopping"
    )
  })
})

describe("a run that asked a question", () => {
  const actor = { run_id: "r1" }
  const person = { run_id: null }
  const start = { id: "m2", actor: person, run: { id: "r1" } }
  const asked = (question: Parameters<typeof runQuestion>[0]) => ({
    id: "m3",
    actor,
    run: { id: "r1" },
    question: runQuestion(question),
  })

  it("says how long it worked before it paused", () => {
    expect(
      liveLineText(
        request({
          state: "input_required",
          started_at: "2026-11-25T14:00:00Z",
          steps: [step(), step()],
          question: runQuestion(),
        })
      )
    ).toBe("Paused after 40 s · 2 steps")
  })

  it("keeps its card above an open question", () => {
    expect(runCardAfter([start, asked({})], "r1")).toBe("m2")
    expect(runCardAfter([asked({})], "r1")).toBeNull()
  })

  it("moves its card below the answer", () => {
    const typed = { id: "m4", actor: person, run: null }
    const later = { id: "m5", actor: person, run: null }
    expect(
      runCardAfter([start, asked({ state: "answered" }), later], "r1")
    ).toBe("m3")
    expect(
      runCardAfter(
        [start, asked({ state: "answered", reply: "eu" }), typed, later],
        "r1"
      )
    ).toBe("m4")
  })

  it("keeps the question among shared replies", () => {
    const answer = { id: "m6", actor }
    const question = asked({})
    expect(sharedRepliesBesideRunCard([start, question, answer], "r1")).toEqual(
      [start, question]
    )
  })
})

describe("runCardAfter", () => {
  it("puts the run card after the reply that asked for it", () => {
    const comment = chatMessage({ id: "m2", run: null })
    const question = chatMessage({
      id: "m3",
      run: { id: "r1", kind: "ask", state: "succeeded" },
    })
    expect(runCardAfter([comment, question], "r1")).toBe("m3")
  })

  it("leaves the card under the root when the root asked for it", () => {
    const followUp = chatMessage({
      id: "m2",
      run: { id: "r2", kind: "ask", state: "succeeded" },
    })
    expect(runCardAfter([followUp], "r1")).toBeNull()
    expect(runCardAfter([], "r1")).toBeNull()
    expect(runCardAfter([followUp], null)).toBeNull()
  })
})

describe("sharedRepliesBesideRunCard", () => {
  it("leaves out the reply the card's own run wrote", () => {
    const question = { id: "m2", actor: { run_id: null } }
    const written = { id: "m3", actor: { run_id: "r1" } }
    const other = { id: "m4", actor: { run_id: "r2" } }
    expect(
      sharedRepliesBesideRunCard([question, written, other], "r1")
    ).toEqual([question, other])
    expect(sharedRepliesBesideRunCard([question, written], null)).toEqual([
      question,
      written,
    ])
  })
})

describe("answeredRun", () => {
  const actor = { run_id: "r1", label: "Observer" }
  it("is the run of a reply that carries its answer", () => {
    expect(answeredRun({ actor, answer: { finding: {} } })).toBe("r1")
  })

  it("is none for a reply with no answer, such as a failed run's or a person's", () => {
    expect(answeredRun({ actor, answer: null })).toBeNull()
    expect(answeredRun({ actor })).toBeNull()
    expect(
      answeredRun({ actor: { run_id: null, label: "Ada" }, answer: {} })
    ).toBeNull()
  })
})

describe("answeringAgent", () => {
  it("names only a custom agent, so the built-in agent keeps its own mark", () => {
    const actor = { run_id: "r1", label: "Triage" }
    expect(
      answeringAgent({
        actor: { ...actor, agent: { kind: "custom", name: "x" } },
      })
    ).toBe("Triage")
    expect(
      answeringAgent({
        actor: { ...actor, agent: { kind: "builtin", name: "Observer" } },
      })
    ).toBeNull()
    expect(answeringAgent({ actor: { ...actor, agent: null } })).toBeNull()
  })
})

describe("runCardId", () => {
  it("shows the run under the question that started it", () => {
    expect(runCardId(root(), "r1")).toBe("r1")
  })

  it("leaves a follow-up's run to the replies, in order", () => {
    expect(runCardId(root(), "r2")).toBeNull()
  })

  it("leaves it out when the root is an answer", () => {
    const answer = chatMessage({
      kind: "run",
      run: { id: "r1", kind: "investigate", state: "succeeded" },
    })
    expect(runCardId(answer, "r1")).toBeNull()
    expect(runCardId(answer, "r2")).toBeNull()
  })

  it("shows nothing without a root or a run", () => {
    expect(runCardId(undefined, "r1")).toBeNull()
    expect(runCardId(chatMessage({ run: null }), null)).toBeNull()
  })
})
