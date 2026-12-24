import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"

import { chipParts, describeAnchor, encodedBytes, type Anchor } from "./anchor"
import { followUpPlaceholder } from "./composer-run"
import {
  choiceAfterEffort,
  choiceAfterModel,
  choiceHidden,
  choiceText,
  providerGroups,
  resolveChoice,
  sentChoice,
  withModelChoice,
} from "./model-choice"
import {
  answerKind,
  answerMetaText,
  citesEvidence,
  coverageLineText,
  evidenceNumeral,
  runSummaryText,
  runToolsText,
  stepMarks,
  stepsLabel,
} from "./thread-answer-model"
import { participantsLabel, threadParticipantsOf } from "./thread-participants"
import {
  askedAgentName,
  panelText,
  replyCountText,
  runLineText,
  runProgress,
  threadStatus,
  unansweredRun,
} from "./thread-state"
import {
  chosenDelivery,
  placeKey,
  recipientName,
  sendBlockOf,
  oneAgentText,
} from "./use-composer"
import { threadPlace } from "./delivery"

const at = "2026-11-25T14:05:00Z"
const later = "2026-11-25T14:35:30Z"
const pos = { x: 0.5, y: 0.25 }

describe("anchors", () => {
  it.each<[Anchor, string]>([
    [{ kind: "time", pos, from: at }, "the moment 2026-11-25 14:05 UTC"],
    [
      { kind: "range", pos, from: at, to: later },
      "the range 2026-11-25 14:05 UTC to 2026-11-25 14:35:30 UTC",
    ],
    [
      { kind: "series", pos, series: { route: "/cart", job: "api" } },
      "the series job=api, route=/cart",
    ],
    [
      { kind: "point", pos, from: at, series: { route: "/cart" } },
      "the point at 2026-11-25 14:05 UTC on the series route=/cart",
    ],
    [
      {
        kind: "row",
        pos,
        row: {
          id: "0123456789abcdef0123",
          name: "cart",
          empty: "",
          status: "Unset",
        },
        quote: "timeout",
      },
      "the row 01234567…, cart, timeout",
    ],
    [{ kind: "column", pos, column: "latency" }, "the column latency"],
    [
      { kind: "cell", pos, column: "p99", row: { svc: "cart" } },
      "the cell p99 in the row cart",
    ],
    [{ kind: "cell", pos, column: "p99" }, "the cell p99"],
    [
      { kind: "bar", pos, category: "GET", series: { a: "1" } },
      "the bar GET of the series a=1",
    ],
    [{ kind: "segment", pos, category: "5xx" }, "the segment 5xx"],
    [
      { kind: "heat_cell", pos, category: "100ms", from: at },
      "the heat cell 100ms at 2026-11-25 14:05 UTC",
    ],
    [{ kind: "slice", pos, category: "cart" }, "the slice cart"],
    [{ kind: "value", pos, series: { name: "sum(rate(x[5m]))" } }, "the value"],
    [
      { kind: "value", pos, series: { name: "errors" } },
      "the value of the series name=errors",
    ],
    [
      {
        kind: "log_line",
        pos,
        quote: "boom",
        from: at,
        series: { app: "cart" },
      },
      'the log line "boom" at 2026-11-25 14:05 UTC, in the series app=cart',
    ],
    [{ kind: "log_line", pos }, "the log line"],
    [
      { kind: "span", pos, id: "abc", quote: "GET /cart" },
      "the span abc, GET /cart",
    ],
    [{ kind: "element", pos, id: "e1" }, "the element e1"],
    [{ kind: "text", pos, quote: "hello" }, 'the text "hello"'],
    [{ kind: "title", pos, shown: "Errors" }, "the title (Errors)"],
    [
      {
        kind: "variable",
        pos,
        id: "env",
        window: { from: "now-1h", to: "now" },
      },
      "the variable env, last hour",
    ],
    [
      { kind: "position", pos, window: { from: "now-6h", to: "now" } },
      "a spot at 50%, 25%, last 6 hours",
    ],
    [
      { kind: "title", pos, window: { from: "a", to: "b" } },
      "the title, a to b",
    ],
  ])("describes %j", (anchor, text) => {
    expect(describeAnchor(anchor, "UTC")).toBe(text)
  })

  it("shortens times and drops the article on a chip", () => {
    expect(chipParts({ kind: "time", pos, from: at }, "UTC")).toEqual({
      subject: "moment 25 Nov 14:05 UTC",
      shown: null,
      window: null,
    })
    expect(
      chipParts(
        { kind: "range", pos, from: at, to: "2026-11-26T01:00:00Z" },
        "UTC"
      ).subject
    ).toBe("range 25 Nov 14:05 to 26 Nov 01:00 UTC")
    expect(
      chipParts({ kind: "range", pos, from: at, to: later }, "UTC").subject
    ).toBe("range 25 Nov 14:05 to 14:35:30 UTC")
    expect(chipParts({ kind: "position", pos }, "UTC").subject).toBe("spot")
  })

  it("writes a chip in the zone of the panel and names it only when it is not the browser's", () => {
    const point: Anchor = { kind: "time", pos, from: at }
    expect(chipParts(point, "Asia/Kolkata").subject).toBe(
      "moment 25 Nov 19:35 Asia/Kolkata"
    )
    expect(chipParts(point, undefined).subject).toMatch(
      /^moment \d{1,2} \w{3} \d{2}:\d{2}$/
    )
  })

  it("counts bytes the way Go escapes them", () => {
    expect(encodedBytes({ a: "x" })).toBe(9)
    expect(encodedBytes({ a: "<&>" })).toBe(26)
    expect(encodedBytes({ a: " " })).toBe(14)
  })
})

describe("composer hints", () => {
  const base = {
    active: false,
    command: null,
    about: null,
    dashboardTitle: "Checkout",
    replaying: false,
    afterFinding: false,
    scoped: true,
    narrow: false,
    queued: false,
  }

  it.each([
    [{ active: true }, "Queue a follow-up"],
    [{ active: true, queued: true }, "Add to the queued message"],
    [{ active: true, queued: true, narrow: true }, "Add to the queued message"],
    [
      { command: "investigate" as const, replaying: true },
      "Investigate inside the replay window",
    ],
    [
      { command: "investigate" as const, about: "dashboard" as const },
      "Investigate something on Checkout",
    ],
    [{ command: "investigate" as const }, "Describe what to investigate"],
    [{ afterFinding: true }, "Ask about this answer"],
    [
      { about: "dashboard" as const },
      "Ask about Checkout, or describe a change",
    ],
    [{ about: "observation" as const }, "Ask about this observation"],
    [{ replaying: true }, "Ask inside the replay window"],
    [{ scoped: false }, "Ask about your services, or describe what you need"],
    [{ narrow: true }, "Ask a follow-up"],
    [{}, "Ask about your services, or describe what you need"],
  ])("places %j", (patch, text) => {
    expect(followUpPlaceholder({ ...base, ...patch })).toBe(text)
  })
})

describe("model choice", () => {
  const entry = (patch: object) =>
    fixture(componentSchemas.ModelEntry, {
      id: "anthropic/sonnet",
      provider: "anthropic",
      model: "sonnet",
      label: "Sonnet",
      efforts: ["low", "medium", "high"],
      default_effort: "medium",
      priced: true,
      ...patch,
    })
  const sonnet = entry({})
  const haiku = entry({
    id: "anthropic/haiku",
    model: "haiku",
    label: "Haiku",
    efforts: [],
    default_effort: null,
  })
  const gpt = entry({
    id: "openai/gpt",
    provider: "openai",
    model: "gpt",
    label: "GPT",
    efforts: ["low", "high"],
    default_effort: "high",
    priced: false,
  })
  const catalogue = {
    models: [sonnet, haiku, gpt],
    default_model: "anthropic/sonnet",
  }

  it("uses the workspace default when nothing is stored", () => {
    expect(resolveChoice(null, catalogue)).toEqual({
      entry: sonnet,
      effort: "medium",
    })
    expect(
      resolveChoice(null, { ...catalogue, default_model: "openai/gpt" })
    ).toEqual({ entry: gpt, effort: "high" })
    expect(
      resolveChoice(null, { models: [haiku], default_model: null })
    ).toEqual({ entry: haiku, effort: null })
    expect(resolveChoice(null, undefined)).toBeNull()
    expect(resolveChoice(null, { models: [], default_model: null })).toBeNull()
  })

  it("keeps a stored model and effort the model takes", () => {
    expect(
      resolveChoice({ model: "openai/gpt", effort: "low" }, catalogue)
    ).toEqual({ entry: gpt, effort: "low" })
  })

  it("falls back to the default when the stored model left the catalogue", () => {
    expect(
      resolveChoice({ model: "openai/gone", effort: "low" }, catalogue)
    ).toEqual({ entry: sonnet, effort: "medium" })
  })

  it("falls back to the model's default effort when it does not take the stored one", () => {
    expect(
      resolveChoice({ model: "openai/gpt", effort: "medium" }, catalogue)
    ).toEqual({ entry: gpt, effort: "high" })
    expect(
      resolveChoice({ model: "anthropic/haiku", effort: "high" }, catalogue)
    ).toEqual({ entry: haiku, effort: null })
  })

  it("hides the control for one model that takes no effort", () => {
    expect(choiceHidden(undefined)).toBe(true)
    expect(choiceHidden({ models: [], default_model: null })).toBe(true)
    expect(choiceHidden({ models: [haiku], default_model: haiku.id })).toBe(
      true
    )
    expect(choiceHidden({ models: [sonnet], default_model: sonnet.id })).toBe(
      false
    )
    expect(
      choiceHidden({ models: [haiku, gpt], default_model: haiku.id })
    ).toBe(false)
    expect(
      choiceHidden({ models: [haiku, haiku], default_model: haiku.id })
    ).toBe(false)
  })

  it("sends only what the user picked and the model still takes", () => {
    expect(sentChoice(null, catalogue)).toEqual({})
    expect(sentChoice({ model: "gone/x", effort: "low" }, catalogue)).toEqual(
      {}
    )
    expect(
      sentChoice({ model: "openai/gpt", effort: "low" }, catalogue)
    ).toEqual({ model: "openai/gpt", effort: "low" })
    expect(
      sentChoice({ model: "openai/gpt", effort: "medium" }, catalogue)
    ).toEqual({ model: "openai/gpt", effort: "high" })
    expect(
      sentChoice({ model: "anthropic/haiku", effort: "high" }, catalogue)
    ).toEqual({ model: "anthropic/haiku" })
    expect(withModelChoice({ x: 1 }, {})).toEqual({ x: 1 })
    expect(withModelChoice({ x: 1 }, { model: "a", effort: "low" })).toEqual({
      x: 1,
      model: "a",
      effort: "low",
    })
  })

  it("sends the stored pick as it is while the catalogue is missing", () => {
    expect(
      sentChoice({ model: "openai/gpt", effort: "low" }, undefined)
    ).toEqual({ model: "openai/gpt", effort: "low" })
    expect(sentChoice({ model: "gpt", effort: null }, undefined)).toEqual({
      model: "gpt",
    })
  })

  it("finds a bare model name in the catalogue", () => {
    expect(
      resolveChoice({ model: "gpt", effort: null }, catalogue)?.entry
    ).toBe(gpt)
    expect(sentChoice({ model: "gpt", effort: null }, catalogue)).toEqual({
      model: "openai/gpt",
      effort: "high",
    })
  })

  it("leaves the effort unset where the model has none of its own", () => {
    const quiet = entry({ default_effort: null })
    const open = { models: [quiet], default_model: quiet.id }
    expect(resolveChoice(null, open)).toEqual({ entry: quiet, effort: null })
    expect(
      resolveChoice({ model: quiet.id, effort: "high" }, open)?.effort
    ).toBe("high")
    expect(sentChoice({ model: quiet.id, effort: null }, open)).toEqual({
      model: quiet.id,
    })
    expect(choiceAfterEffort({ entry: quiet, effort: "high" }, null)).toEqual({
      model: quiet.id,
      effort: null,
    })
  })

  it("keeps the effort across models that take it and resets it otherwise", () => {
    const now = { entry: sonnet, effort: "low" }
    expect(choiceAfterModel(now, gpt)).toEqual({
      model: "openai/gpt",
      effort: "low",
    })
    expect(choiceAfterModel({ entry: sonnet, effort: "medium" }, gpt)).toEqual({
      model: "openai/gpt",
      effort: "high",
    })
    expect(choiceAfterModel(now, haiku)).toEqual({
      model: "anthropic/haiku",
      effort: null,
    })
    expect(choiceAfterEffort(now, "high")).toEqual({
      model: "anthropic/sonnet",
      effort: "high",
    })
  })

  it("names the model with its effort as the settings page does", () => {
    expect(choiceText({ entry: sonnet, effort: "high" })).toBe("Sonnet · High")
    expect(choiceText({ entry: gpt, effort: "xhigh" })).toBe("GPT · Extra high")
    expect(choiceText({ entry: haiku, effort: null })).toBe("Haiku")
  })

  it("groups models by provider in catalogue order", () => {
    expect(
      providerGroups([sonnet, gpt, haiku]).map((group) => [
        group.provider,
        group.models.map((model) => model.label),
      ])
    ).toEqual([
      ["anthropic", ["Sonnet", "Haiku"]],
      ["openai", ["GPT"]],
    ])
  })

  it("labels a group by the name of the provider an Admin added", () => {
    const record = entry({
      id: "prov-k3f9a2x7/llama",
      provider: "prov-k3f9a2x7",
      provider_label: "Local vLLM",
      environment: false,
      model: "llama",
      label: "llama",
    })
    expect(
      providerGroups([sonnet, gpt, record]).map((group) => group.label)
    ).toEqual(["Anthropic", "OpenAI-compatible", "Local vLLM"])
  })
})

describe("answers in threads", () => {
  it.each([
    ["E12", "12"],
    ["Evidence", "Evidence"],
  ])("numbers evidence %s", (label, numeral) => {
    expect(evidenceNumeral(label)).toBe(numeral)
  })

  it("knows whether claims cite evidence", () => {
    const claim = { text: "x", figures: [], evidence: ["E1"], inferred: false }
    expect(citesEvidence([claim])).toBe(true)
    expect(citesEvidence([{ ...claim, inferred: true }])).toBe(false)
    expect(citesEvidence([{ ...claim, evidence: [] }])).toBe(false)
  })

  it("summarises steps and time", () => {
    expect(answerMetaText(1, undefined)).toBe("1 step")
    expect(answerMetaText(3, "4s")).toBe("3 steps · 4s")
  })

  it("lists what was and was not checked", () => {
    expect(
      coverageLineText(
        {
          checked: ["prom", "loki"],
          checked_datasources: [{ uid: "prom", name: "Prometheus" }],
          not_checked: [
            {
              name: "Tempo",
              datasource: null,
              reason: "no_access",
              note: null,
            },
            { name: "x", datasource: "prom", reason: "timed_out", note: null },
          ],
        },
        "last hour"
      )
    ).toBe(
      "Window last hour · Checked Prometheus, loki · Not checked Tempo, Prometheus"
    )
    expect(coverageLineText({}, null)).toBeNull()
  })

  it("marks the last steps and the one running", () => {
    expect(stepMarks([{ status: "ok" }, { status: "error" }], true)).toEqual([
      "ok",
      "error",
      "live",
    ])
    expect(stepMarks(Array(30).fill({ status: "ok" }), false)).toHaveLength(24)
    expect(stepsLabel(1, false)).toBe("1 step")
    expect(stepsLabel(2, true)).toBe("2 steps, working on the next")
  })

  it("describes who ran an answer and what it read", () => {
    expect(runSummaryText({ calls: 1, assigned_kind: "builtin" })).toBe(
      "1 call · Observer"
    )
    expect(runSummaryText({ calls: 3, assigned_kind: "mcp" })).toBe(
      "3 MCP calls · connected agent"
    )
    expect(runSummaryText({ calls: 2, assigned_kind: "a2a" })).toBe(
      "2 MCP calls · A2A agent"
    )
    const tools = [
      { name: "query", source: null, calls: 1 },
      { name: "search", source: "github", calls: 1 },
    ]
    expect(runToolsText({ tools, assigned_kind: "builtin" })).toBe(
      "Read through MCP: search (github)"
    )
    expect(runToolsText({ tools, assigned_kind: "service_account" })).toBe(
      "Read through MCP: query, search (github)"
    )
    expect(runToolsText({ tools: [], assigned_kind: "mcp" })).toBeNull()
  })

  it("calls an answer with a cause an investigation", () => {
    expect(answerKind({ hypotheses: [] })).toBe("Ask")
    expect(
      answerKind({ causes: [fixture(componentSchemas.FindingCause, {})] })
    ).toBe("Investigate")
    expect(
      answerKind({
        root_cause: { component: "a", kind: "deploy", summary: "s" },
      })
    ).toBe("Investigate")
  })
})

describe("thread participants and state", () => {
  const actor = (patch: object) =>
    fixture(componentSchemas.Actor, {
      kind: "user",
      id: "u1",
      name: "Ada",
      origin: "web",
      client: null,
      run_id: null,
      label: "Ada",
      ...patch,
    })

  it("lists each participant once with the agents named", () => {
    const users = threadParticipantsOf([
      actor({}),
      actor({}),
      actor({ run_id: "r1" }),
      actor({ run_id: "r2" }),
      actor({ origin: "mcp", client: "Claude" }),
      actor({
        id: "u2",
        name: "Grace",
        label: "Claude",
        origin: "mcp",
        client: "Claude",
        run_id: "r3",
        agent: { kind: "mcp", name: "Claude", client: "Claude" },
      }),
      actor({
        kind: "service_account",
        id: "s2",
        name: "ci",
        origin: "api",
        client: null,
      }),
      actor({
        kind: "service_account",
        id: "s3",
        name: "x",
        origin: "mcp",
        client: null,
      }),
    ])
    expect(users.map((user) => user.label)).toEqual([
      "Ada",
      "Observer",
      "Claude",
      "ci",
      "x",
    ])
    expect(participantsLabel(users.slice(0, 2))).toBe(
      "In this discussion: Ada, Observer"
    )
  })

  it("keeps two connected agents of one user apart", () => {
    const connected = (name: string, runId: string) =>
      actor({
        label: name,
        origin: "mcp",
        run_id: runId,
        agent: { kind: "mcp", name, client: null },
      })
    const users = threadParticipantsOf([
      connected("Claude Code", "r1"),
      connected("Cursor", "r2"),
      connected("Claude Code", "r3"),
    ])
    expect(users.map((user) => user.label)).toEqual(["Claude Code", "Cursor"])
  })

  it.each([
    [
      { status: "resolved", resolved_by_version: 4, resolved_actor: null },
      { kind: "allowed" },
      { kind: "resolved", text: "Resolved by version 4" },
    ],
    [
      {
        status: "resolved",
        resolved_by_version: null,
        resolved_actor: { label: "Ada", acting_for: null, agent: null },
      },
      { kind: "allowed" },
      { kind: "resolved", text: "Resolved by Ada" },
    ],
    [
      {
        status: "resolved",
        resolved_by_version: null,
        resolved_actor: {
          label: "Observer",
          acting_for: { kind: "user", id: "u1", name: "Ada" },
          agent: { kind: "builtin", name: "Observer", client: null },
        },
      },
      { kind: "allowed" },
      { kind: "resolved", text: "Resolved by Observer, asked by Ada" },
    ],
    [
      { status: "resolved", resolved_by_version: null, resolved_actor: null },
      { kind: "allowed" },
      { kind: "resolved", text: "Resolved by someone" },
    ],
    [
      { status: "open", resolved_by_version: null, resolved_actor: null },
      { kind: "no-model" },
      { kind: "open", text: "Open, waiting for Claude" },
    ],
    [
      { status: "open", resolved_by_version: null, resolved_actor: null },
      { kind: "allowed" },
      { kind: "open", text: "Open" },
    ],
  ] as const)("states a thread %#", (thread, gate, status) => {
    expect(threadStatus(thread as never, gate, "Claude")).toEqual(status)
  })

  it("words where a thread sits", () => {
    expect(panelText(null, null)).toBeUndefined()
    expect(panelText("p1", null)).toBe("on a removed panel")
    expect(panelText("p1", "Errors")).toBe("on")
    expect(replyCountText(1)).toBe("1 reply")
    expect(replyCountText(3)).toBe("3 replies")
  })

  it("finds a run nobody has answered yet", () => {
    const run = { id: "r1" }
    expect(unansweredRun({ run: null }, [])).toBeNull()
    expect(
      unansweredRun({ run } as never, [{ actor: actor({ run_id: "r1" }) }])
    ).toBeNull()
    expect(unansweredRun({ run } as never, [{ actor: actor({}) }])).toBe(run)
  })

  it("names the agent that was asked and how it is going", () => {
    const mentions = [{ kind: "mcp", id: "g1", name: "Claude" }]
    expect(
      askedAgentName({ mentions } as never, { assigned_kind: "builtin" })
    ).toBe("Observer")
    expect(
      askedAgentName({ mentions } as never, { assigned_kind: "mcp" })
    ).toBe("Claude")
    expect(
      askedAgentName(
        { mentions: [] },
        {
          assigned_kind: "service_account",
        }
      )
    ).toBe("The agent")

    expect(runProgress(undefined, "queued")).toBe("queued")
    expect(
      runProgress({ status: "running", state: "canceling" }, "queued")
    ).toBe("canceling")
    expect(runProgress({ status: "failed", state: "canceled" }, "queued")).toBe(
      "canceled"
    )
    expect(runProgress({ status: "succeeded" }, "queued")).toBe("succeeded")

    const builtin = { assigned_kind: "builtin" as const }
    expect(runLineText({ assigned_kind: "mcp" }, "running", "Claude")).toBe(
      "Claude was asked"
    )
    expect(
      (
        [
          "canceling",
          "canceled",
          "queued",
          "running",
          "succeeded",
          "failed",
        ] as const
      ).map((progress) => runLineText(builtin, progress, "Observer"))
    ).toEqual([
      "Stopping",
      "Stopped",
      "Observer is working on it",
      "Observer is working on it",
      "Observer finished",
      "Observer could not finish",
    ])
  })
})

describe("composer recipients", () => {
  const agents = [{ kind: "mcp" as const, id: "G1", name: "Claude" }]

  it("names who the agent message goes to", () => {
    expect(
      recipientName(
        { kind: "chat", chatId: null },
        "@[Claude](mcp:0b0e5c9e-1111-4a6b-8c7d-9e0f1a2b3c4d) hi",
        []
      )
    ).toBe("Claude")
    expect(
      recipientName(
        threadPlace("t1", {
          agent: { kind: "builtin", id: null },
          agent_off: false,
        }),
        "hi",
        []
      )
    ).toBe("Observer")
    expect(
      recipientName(
        threadPlace("t1", {
          agent: { kind: "mcp", id: "g1" },
          agent_off: false,
        }),
        "hi",
        agents
      )
    ).toBe("Claude")
    expect(
      recipientName(
        threadPlace("t1", {
          agent: { kind: "mcp", id: "zz" },
          agent_off: false,
        }),
        "hi",
        agents
      )
    ).toBe("the thread's agent")
    expect(recipientName({ kind: "chat", chatId: "c1" }, "hi", [])).toBe(
      "Observer"
    )
  })

  it("keeps a chosen delivery only where the place lets it flip", () => {
    expect(chosenDelivery(threadPlace("t1"), "hi", { to: "agent" })).toEqual({
      to: "agent",
      visibleTo: "everyone",
    })
    expect(
      chosenDelivery({ kind: "chat", chatId: null }, "hi", { to: "everyone" })
    ).toEqual({ to: "agent", visibleTo: "me" })
  })

  it("keys each place", () => {
    expect(placeKey({ kind: "chat", chatId: null })).toBe("chat:")
    expect(placeKey({ kind: "chat", chatId: "c1", threadId: "t1" })).toBe(
      "chat:c1:t1"
    )
    expect(placeKey(threadPlace("t1"))).toBe("thread:t1")
    expect(placeKey({ kind: "canvas", tool: "comment" })).toBe("canvas:comment")
  })

  it("blocks a message naming two agents or one the gate stops", () => {
    expect(
      sendBlockOf(
        "@observer and @[C](mcp:0b0e5c9e-1111-4a6b-8c7d-9e0f1a2b3c4d)",
        { to: "agent", visibleTo: "me" },
        { kind: "allowed" }
      )
    ).toBe(oneAgentText)
    expect(
      sendBlockOf(
        "hi",
        { to: "agent", visibleTo: "me" },
        { kind: "blocked", reason: "no" }
      )
    ).toBe("no")
    expect(
      sendBlockOf(
        "hi",
        { to: "everyone", visibleTo: "everyone" },
        { kind: "blocked", reason: "no" }
      )
    ).toBeNull()
  })
})
