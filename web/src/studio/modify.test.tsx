import { screen, waitFor, within } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { draftJob, drafting, draftJobId } from "@/test/drafts"
import { fixture } from "@/test/api-fixtures"
import { must } from "@/test/must"
import { ada, asRole, problem, renderApp, type Routes } from "@/test/web-app"
import { pageOf } from "@/test/paged"

import type { CustomAgent } from "./queries"

const agentId = "0a1b2c3d-0000-4000-8000-0000000000c1"
const errorTriggerId = "0a1b2c3d-0000-4000-8000-0000000000a1"
const deployTriggerId = "0a1b2c3d-0000-4000-8000-0000000000a2"

const errorRule = {
  kind: "rule",
  rule: {
    datasource_uid: "prom",
    signal: "error_rate",
    service: "checkout",
    comparison: "above",
    threshold: 2,
    hold_seconds: 300,
  },
  cooldown_seconds: 1800,
} as const

const latencyRule = {
  kind: "rule",
  rule: {
    datasource_uid: "prom",
    signal: "p95_latency_ms",
    service: "payment",
    comparison: "above",
    threshold: 800,
    hold_seconds: 300,
  },
  cooldown_seconds: 1800,
} as const

const connection: NonNullable<CustomAgent["a2a"]> = {
  card_url: "https://incidents.acme.internal/.well-known/agent-card.json",
  binding: "JSONRPC",
  endpoint_url: "https://incidents.acme.internal/a2a",
  skills: [],
  auth_kind: "bearer",
  secret_set: true,
  role: "viewer",
  write_mode: "propose",
  allow_private: false,
  card_fetched_at: "2026-12-10T10:00:00Z",
}

function customAgent(patch: Record<string, unknown> = {}) {
  return fixture(componentSchemas.CustomAgent, {
    id: agentId,
    name: "Checkout watcher",
    version: 3,
    owner: { kind: "user", id: "u1", name: "Ada Lovelace" },
    instructions: "Watch checkout for errors.",
    datasource_uids: [],
    folder_ids: [],
    tools: [],
    tell: { users: [], teams: [] },
    model: null,
    effort: null,
    state: "active",
    observation_id: null,
    a2a: null,
    runs: null,
    allowed_actions: ["update"],
    ...patch,
  })
}

function trigger(id: string, patch: Record<string, unknown> = {}) {
  return fixture(componentSchemas.CustomAgentTrigger, {
    id,
    agent_id: agentId,
    kind: "rule",
    state: "active",
    cooldown_seconds: 1800,
    event: null,
    rule: { ...errorRule.rule, interval_seconds: 60 },
    schedule: null,
    rule_status: null,
    next_due_at: null,
    last_woke_at: null,
    last_firing: null,
    ...patch,
  })
}

const deploySchedule = {
  kind: "schedule",
  schedule: { interval_seconds: 3600 },
  cooldown_seconds: 0,
} as const

function change(patch: Record<string, unknown> = {}) {
  const base = typeof patch.base_version === "number" ? patch.base_version : 3
  return fixture(componentSchemas.CustomAgentChange, {
    agent_id: agentId,
    base_version: base,
    from_version: base,
    to_version: base + 1,
    fields: ["triggers"],
    add_triggers: [latencyRule],
    remove_triggers: [deployTriggerId],
    rows: [
      {
        field: "trigger",
        state: "removed",
        before: deploySchedule,
        after: null,
        trigger_id: deployTriggerId,
        trigger_index: null,
      },
      {
        field: "trigger",
        state: "added",
        before: null,
        after: latencyRule,
        trigger_id: null,
        trigger_index: 1,
      },
    ],
    ...patch,
  })
}

const replay = fixture(componentSchemas.CustomAgentTriggerBacktest, {
  kind: "rule",
  from: "2026-11-27T10:00:00Z",
  to: "2026-12-04T10:00:00Z",
  matching: 2,
  would_wake: 2,
  truncated: false,
  no_data: false,
  series: [],
  threshold: 800,
  estimated_spend_usd: 0.8,
  upper_bound_spend_usd: 1.6,
})

const backtests = [{ trigger_index: 1, backtest: replay, problem: null }]

function drafted(made: ReturnType<typeof draft>) {
  return { ...made, window_seconds: 604800, backtests }
}

function draft(patch: Record<string, unknown> = {}) {
  return fixture(componentSchemas.CustomAgentDraft, {
    run_id: "draft-run-1",
    number: 1,
    name: "Checkout watcher",
    instructions: "Watch checkout for 5xx errors.",
    datasource_uids: ["prom"],
    folder_ids: [],
    tools: ["query_range"],
    triggers: [errorRule, latencyRule],
    cost_cap_usd: 1.5,
    monthly_cap_usd: 40,
    acts_as: { kind: "user", id: "u1", name: "Ada Lovelace" },
    writes_to: { observation_title: "Checkout watcher" },
    changed: ["triggers"],
    left_out: [],
    change: change(),
    ...patch,
  })
}

function answer(made: ReturnType<typeof draft>) {
  return Response.json(
    fixture(componentSchemas.CustomAgentDraftResult, {
      draft: made,
      existing: [],
      window_seconds: 604800,
      backtests,
    })
  )
}

function started(patch: Record<string, unknown> = {}) {
  return draft({
    run_id: "draft-run-2",
    changed: [],
    triggers: [errorRule, deploySchedule],
    change: change({
      fields: [],
      add_triggers: [],
      remove_triggers: [],
      rows: [],
    }),
    ...patch,
  })
}

function startedAnswer() {
  return Response.json(
    fixture(componentSchemas.CustomAgentDraftResult, {
      draft: started(),
      existing: [],
      window_seconds: 604800,
      backtests: [],
    })
  )
}

function app(url: string, routes: Routes = {}, role = asRole("editor")) {
  return renderApp(url, {
    principal: role,
    routes: {
      [`GET /custom-agents/${agentId}`]: customAgent(),
      [`GET /custom-agents/${agentId}/triggers`]: {
        triggers: [
          trigger(errorTriggerId),
          trigger(deployTriggerId, {
            kind: "schedule",
            rule: null,
            schedule: { interval_seconds: 3600 },
          }),
        ],
      },
      "GET /custom-agent-tools": { tools: [] },
      "GET /datasources": pageOf("datasources", [
        fixture(componentSchemas.DatasourceStatus, {
          uid: "prom",
          name: "Prometheus prod",
          type: "prometheus",
        }),
      ]),
      "POST /custom-agents/backtest": Response.json(
        fixture(componentSchemas.CustomAgentTriggerBacktest, {
          kind: "rule",
          from: "2026-11-27T10:00:00Z",
          to: "2026-12-04T10:00:00Z",
          matching: 2,
          would_wake: 2,
          truncated: false,
          no_data: false,
          series: [],
          threshold: 2,
          estimated_spend_usd: null,
          upper_bound_spend_usd: 0.8,
        })
      ),
      "GET /agent": Response.json(
        fixture(componentSchemas.AgentInfo, { available: true })
      ),
      ...routes,
    },
  })
}

async function ask(user: ReturnType<typeof app>["user"], request: string) {
  await user.type(await screen.findByLabelText("Describe the change"), request)
  await user.click(screen.getByRole("button", { name: "Ask for the change" }))
}

afterEach(() => {
  vi.unstubAllGlobals()
  localStorage.clear()
})

describe("Modify agent", () => {
  it("is offered on the agent page to someone who may update a scoped agent", async () => {
    app(`/agents/custom/${agentId}/setup`)
    expect(
      await screen.findByRole("button", { name: "Modify agent" })
    ).toBeInTheDocument()
  })

  it("opens as a panel on the agent page with a link to the full page", async () => {
    const { user, router } = app(`/agents/custom/${agentId}/setup`)
    await user.click(
      await screen.findByRole("button", { name: "Modify agent" })
    )
    const panel = await screen.findByRole("complementary", {
      name: "Modify agent",
    })
    expect(
      within(panel).getByRole("link", { name: "Open full page" })
    ).toHaveAttribute("href", `/agents/custom/${agentId}/modify`)
    expect(within(panel).getByLabelText("Describe the change")).toBeVisible()
    await user.click(within(panel).getByRole("button", { name: "Close" }))
    await waitFor(() => {
      expect(
        screen.queryByRole("complementary", { name: "Modify agent" })
      ).toBeNull()
    })
    expect(router.state.location.pathname).toBe(
      `/agents/custom/${agentId}/setup`
    )
  })

  it("drafts and applies inside the panel, then closes it on the agent page at the new version", async () => {
    const made = draft()
    let applied = false
    const { user, calls, router } = app(`/agents/custom/${agentId}/setup`, {
      [`GET /custom-agents/${agentId}`]: () =>
        Response.json(
          applied
            ? customAgent({ version: 4, name: "Checkout guardian" })
            : customAgent()
        ),
      ...drafting("/custom-agents/draft", answer(made)),
      [`POST /custom-agents/${agentId}/apply-draft`]: () => {
        applied = true
        return Response.json(
          customAgent({ version: 4, name: "Checkout guardian" })
        )
      },
    })
    await user.click(
      await screen.findByRole("button", { name: "Modify agent" })
    )
    const panel = await screen.findByRole("complementary", {
      name: "Modify agent",
    })
    await user.type(
      within(panel).getByLabelText("Describe the change"),
      "Add a p95 trigger"
    )
    await user.click(
      within(panel).getByRole("button", { name: "Ask for the change" })
    )
    const card = await within(panel).findByRole("region", {
      name: "Modify Checkout watcher",
    })
    expect(
      within(card).getByText("Version 3 to 4 · not applied")
    ).toBeInTheDocument()
    expect(must(calls("POST", "/custom-agents/draft")[0]).body).toEqual({
      time_zone: "UTC",
      request: "Add a p95 trigger",
      agent_id: agentId,
      base_version: 3,
    })
    await user.click(within(card).getByRole("button", { name: "Apply" }))
    await waitFor(() => {
      expect(
        screen.queryByRole("complementary", { name: "Modify agent" })
      ).toBeNull()
    })
    expect(
      must(calls("POST", `/custom-agents/${agentId}/apply-draft`)[0]).body
    ).toEqual({ draft: drafted(made) })
    expect(router.state.location.pathname).toBe(
      `/agents/custom/${agentId}/setup`
    )
    expect(
      await screen.findByText("Applied the change to Checkout guardian")
    ).toBeInTheDocument()
    expect(await screen.findByText("Version 4")).toBeInTheDocument()
  })

  it("keeps the panel open until the apply has answered", async () => {
    let release: (answered: Response) => void = () => undefined
    const answered = new Promise<Response>((resolve) => {
      release = resolve
    })
    const { user } = app(`/agents/custom/${agentId}/setup`, {
      ...drafting("/custom-agents/draft", answer(draft())),
      [`POST /custom-agents/${agentId}/apply-draft`]: () => answered,
    })
    await user.click(
      await screen.findByRole("button", { name: "Modify agent" })
    )
    const panel = await screen.findByRole("complementary", {
      name: "Modify agent",
    })
    await user.type(
      within(panel).getByLabelText("Describe the change"),
      "Add a p95 trigger"
    )
    await user.click(
      within(panel).getByRole("button", { name: "Ask for the change" })
    )
    await user.click(
      await within(panel).findByRole("button", { name: "Apply" })
    )
    await waitFor(() => {
      expect(
        within(panel).getByRole("button", { name: "Close" })
      ).toBeDisabled()
    })
    await user.click(within(panel).getByLabelText("Ask for a change"))
    await user.keyboard("{Escape}")
    expect(
      screen.getByRole("complementary", { name: "Modify agent" })
    ).toBeInTheDocument()

    release(Response.json(customAgent({ version: 4 })))
    await waitFor(() => {
      expect(
        screen.queryByRole("complementary", { name: "Modify agent" })
      ).toBeNull()
    })
  })

  it("carries the requests and the draft from the panel to the full page", async () => {
    const made = draft()
    const { user, calls, router } = app(`/agents/custom/${agentId}/setup`, {
      ...drafting("/custom-agents/draft", answer(made)),
      [`POST /custom-agents/${agentId}/apply-draft`]: Response.json(
        customAgent({ version: 4 })
      ),
    })
    await user.click(
      await screen.findByRole("button", { name: "Modify agent" })
    )
    const panel = await screen.findByRole("complementary", {
      name: "Modify agent",
    })
    await user.type(
      within(panel).getByLabelText("Describe the change"),
      "Add a p95 trigger"
    )
    await user.click(
      within(panel).getByRole("button", { name: "Ask for the change" })
    )
    await within(panel).findByRole("region", {
      name: "Modify Checkout watcher",
    })
    await user.click(
      within(panel).getByRole("link", { name: "Open full page" })
    )

    await waitFor(() => {
      expect(router.state.location.pathname).toBe(
        `/agents/custom/${agentId}/modify`
      )
    })
    const full = await screen.findByRole("complementary", {
      name: "Modify Checkout watcher",
    })
    expect(
      within(full).getByText("Version 3 to 4 · not applied")
    ).toBeInTheDocument()
    expect(screen.getByText("Add a p95 trigger")).toBeInTheDocument()
    expect(calls("POST", "/custom-agents/draft")).toHaveLength(1)

    await user.click(within(full).getByRole("button", { name: "Apply" }))
    await waitFor(() => {
      expect(
        calls("POST", `/custom-agents/${agentId}/apply-draft`)
      ).toHaveLength(1)
    })
    expect(
      must(calls("POST", `/custom-agents/${agentId}/apply-draft`)[0]).body
    ).toEqual({ draft: drafted(made) })
  })

  it("carries the requests that conflicted in the panel, and drafts them again on the full page", async () => {
    let version = 3
    const replies = [
      answer(draft()),
      problem(409, "version_conflict", "Moved from version 3 to 4"),
      answer(draft({ change: change({ base_version: 4 }) })),
    ]
    const { user, calls, router } = app(`/agents/custom/${agentId}/setup`, {
      [`GET /custom-agents/${agentId}`]: () =>
        Response.json(customAgent({ version })),
      ...drafting("/custom-agents/draft", () => replies.shift()),
    })
    await user.click(
      await screen.findByRole("button", { name: "Modify agent" })
    )
    const panel = await screen.findByRole("complementary", {
      name: "Modify agent",
    })
    await user.type(
      within(panel).getByLabelText("Describe the change"),
      "Add a p95 trigger"
    )
    await user.click(
      within(panel).getByRole("button", { name: "Ask for the change" })
    )
    await within(panel).findByRole("region", {
      name: "Modify Checkout watcher",
    })
    await user.type(
      within(panel).getByLabelText("Ask for a change"),
      "Spend less"
    )
    await user.click(
      within(panel).getByRole("button", { name: "Ask for the change" })
    )
    await within(panel).findByRole("alert")
    await user.click(
      within(panel).getByRole("link", { name: "Open full page" })
    )

    await waitFor(() => {
      expect(router.state.location.pathname).toBe(
        `/agents/custom/${agentId}/modify`
      )
    })
    const alert = await screen.findByRole("alert")
    expect(alert).toHaveTextContent("Checkout watcher changed after this draft")
    version = 4
    await user.click(within(alert).getByRole("button", { name: "Draft again" }))
    await screen.findByText("Version 4 to 5 · not applied")
    expect(calls("POST", "/custom-agents/draft")).toHaveLength(3)
    expect(must(calls("POST", "/custom-agents/draft")[2]).body).toEqual({
      time_zone: "UTC",
      request: "Add a p95 trigger\nSpend less",
      agent_id: agentId,
      base_version: 4,
    })
  })

  it("starts the full page empty when nothing was drafted in the panel", async () => {
    const { user } = app(`/agents/custom/${agentId}/setup`)
    await user.click(
      await screen.findByRole("button", { name: "Modify agent" })
    )
    const panel = await screen.findByRole("complementary", {
      name: "Modify agent",
    })
    await user.click(
      within(panel).getByRole("link", { name: "Open full page" })
    )
    expect(await screen.findByText("What should change?")).toBeInTheDocument()
    expect(screen.queryByRole("region", { name: /^Modify / })).toBeNull()
  })

  it("shows a change drafted before a reload, and that the agent moved since", async () => {
    const made = draft()
    localStorage.setItem(
      `observebase-draft-agent-${agentId}:${ada.id}`,
      JSON.stringify({ id: draftJobId, over: "" })
    )
    app(`/agents/custom/${agentId}/modify`, {
      [`GET /custom-agents/${agentId}`]: Response.json(
        customAgent({ version: 4 })
      ),
      [`GET /drafts/${draftJobId}`]: Response.json(
        draftJob({
          kind: "agent",
          state: "succeeded",
          request: "Spend less",
          finished_at: "2026-12-04T10:00:09Z",
          agent: {
            draft: made,
            existing: [],
            window_seconds: 604800,
            backtests: [],
          },
        })
      ),
    })
    expect(await screen.findByText("Spend less")).toBeInTheDocument()
    expect(
      await screen.findByRole("button", { name: "Draft again" })
    ).toBeInTheDocument()
  })

  it("offers to draft again inside the panel when the agent moved", async () => {
    let version = 3
    const replies = [
      answer(draft()),
      answer(draft({ change: change({ base_version: 4 }) })),
    ]
    const { user } = app(`/agents/custom/${agentId}/setup`, {
      [`GET /custom-agents/${agentId}`]: () =>
        Response.json(customAgent({ version })),
      ...drafting("/custom-agents/draft", () => replies.shift()),
      [`POST /custom-agents/${agentId}/apply-draft`]: problem(
        409,
        "version_conflict",
        "Moved from version 3 to 4"
      ),
    })
    await user.click(
      await screen.findByRole("button", { name: "Modify agent" })
    )
    const panel = await screen.findByRole("complementary", {
      name: "Modify agent",
    })
    await user.type(
      within(panel).getByLabelText("Describe the change"),
      "Add a p95 trigger"
    )
    await user.click(
      within(panel).getByRole("button", { name: "Ask for the change" })
    )
    await user.click(
      await within(panel).findByRole("button", { name: "Apply" })
    )
    const draftAgain = await within(panel).findByRole("button", {
      name: "Draft again",
    })
    version = 4
    await user.click(draftAgain)
    expect(
      await within(panel).findByText("Version 4 to 5 · not applied")
    ).toBeInTheDocument()
  })

  it("is not offered without the update action", async () => {
    app(`/agents/custom/${agentId}/setup`, {
      [`GET /custom-agents/${agentId}`]: customAgent({ allowed_actions: [] }),
    })
    await screen.findByRole("heading", { name: "Setup of Checkout watcher" })
    expect(screen.queryByRole("button", { name: "Modify agent" })).toBeNull()
  })

  it("is not offered on a connected agent that may be updated", async () => {
    app(`/agents/custom/${agentId}/setup`, {
      [`GET /custom-agents/${agentId}`]: customAgent({
        a2a: connection,
        allowed_actions: ["update"],
      }),
    })
    await screen.findByRole("button", { name: "More actions" })
    expect(screen.queryByRole("button", { name: "Modify agent" })).toBeNull()
  })

  it("drafts a change from the agent and its version, and names what moves", async () => {
    const { user, calls } = app(`/agents/custom/${agentId}/modify`, {
      ...drafting("/custom-agents/draft", answer(draft())),
    })
    await ask(user, "Also wake it when p95 of payment goes above 800 ms")

    const panel = await screen.findByRole("complementary", {
      name: "Modify Checkout watcher",
    })
    expect(
      within(panel).getByText("Version 3 to 4 · not applied")
    ).toBeInTheDocument()
    const card = within(panel).getByRole("region", {
      name: "Modify Checkout watcher",
    })
    expect(
      within(card).getAllByText(
        "p95 latency of payment above 800 ms for 5 minutes"
      )
    ).toHaveLength(2)
    expect(within(card).getByText("Every hour")).toBeInTheDocument()
    expect(within(card).getAllByText("Wakes on")).toHaveLength(3)
    expect(
      within(card).getByText("2 wakes in 7 days · about $0.80")
    ).toBeInTheDocument()
    expect(must(calls("POST", "/custom-agents/draft")[0]).body).toEqual({
      time_zone: "UTC",
      request: "Also wake it when p95 of payment goes above 800 ms",
      agent_id: agentId,
      base_version: 3,
    })
    expect(calls("POST", `/custom-agents/${agentId}/apply-draft`)).toHaveLength(
      0
    )
  })

  it("revises the draft with the earlier one and without naming the agent again", async () => {
    const replies = [
      answer(draft()),
      answer(draft({ number: 2, changed: ["budget"] })),
    ]
    const { user, calls } = app(`/agents/custom/${agentId}/modify`, {
      ...drafting("/custom-agents/draft", () => replies.shift()),
    })
    await ask(user, "Add a p95 trigger")
    await screen.findByText("Version 3 to 4 · not applied")
    await user.type(screen.getByLabelText("Ask for a change"), "Spend less")
    await user.click(screen.getByRole("button", { name: "Ask for the change" }))
    expect(await screen.findByText("Spend less")).toBeInTheDocument()
    const second = must(calls("POST", "/custom-agents/draft")[1]).body
    expect(second).toMatchObject({
      request: "Spend less",
      previous: { number: 1, change: { base_version: 3 } },
    })
    expect(second).not.toHaveProperty("agent_id")
    expect(second).not.toHaveProperty("base_version")
  })

  it("applies the whole draft as it was returned, naming every removed trigger", async () => {
    const made = draft()
    const { user, calls, router } = app(`/agents/custom/${agentId}/modify`, {
      ...drafting("/custom-agents/draft", answer(made)),
      [`POST /custom-agents/${agentId}/apply-draft`]: Response.json(
        customAgent({ version: 4 })
      ),
    })
    await ask(user, "Add a p95 trigger")
    await user.click(await screen.findByRole("button", { name: "Apply" }))
    await waitFor(() => {
      expect(
        calls("POST", `/custom-agents/${agentId}/apply-draft`)
      ).toHaveLength(1)
    })
    const sent = must(calls("POST", `/custom-agents/${agentId}/apply-draft`)[0])
    expect(sent.body).toEqual({ draft: drafted(made) })
    expect(sent.body).toMatchObject({
      draft: { change: { remove_triggers: [deployTriggerId] } },
    })
    await waitFor(() => {
      expect(router.state.location.pathname).toBe(
        `/agents/custom/${agentId}/setup`
      )
    })
  })

  it("says the agent changed when applying meets a newer version, and drafts again from it", async () => {
    let version = 3
    const replies = [
      answer(draft()),
      answer(
        draft({
          number: 1,
          change: change({ base_version: 4 }),
        })
      ),
    ]
    const { user, calls } = app(`/agents/custom/${agentId}/modify`, {
      [`GET /custom-agents/${agentId}`]: () =>
        Response.json(customAgent({ version })),
      ...drafting("/custom-agents/draft", () => replies.shift()),
      [`POST /custom-agents/${agentId}/apply-draft`]: problem(
        409,
        "version_conflict",
        "Checkout watcher moved from version 3 to 4"
      ),
    })
    await ask(user, "Add a p95 trigger")
    await user.click(await screen.findByRole("button", { name: "Apply" }))

    const alert = await screen.findByRole("alert")
    expect(alert).toHaveTextContent("Checkout watcher changed after this draft")
    expect(screen.getByRole("button", { name: "Apply" })).toBeDisabled()
    await waitFor(() => {
      expect(
        within(alert).getByRole("button", { name: "Draft again" })
      ).toHaveFocus()
    })

    version = 4
    await user.click(within(alert).getByRole("button", { name: "Draft again" }))
    await screen.findByText("Version 4 to 5 · not applied")
    await waitFor(() => {
      expect(screen.getByLabelText("Ask for a change")).toHaveFocus()
    })
    expect(screen.queryByText(/changed after this draft/)).toBeNull()
    expect(screen.getByRole("button", { name: "Apply" })).toBeEnabled()
    expect(must(calls("POST", "/custom-agents/draft")[1]).body).toEqual({
      time_zone: "UTC",
      request: "Add a p95 trigger",
      agent_id: agentId,
      base_version: 4,
    })
  })

  it("drafts again with every request so far when a revision meets a newer version", async () => {
    let version = 3
    const replies = [
      answer(draft()),
      problem(409, "version_conflict", "Moved from version 3 to 4"),
      answer(draft({ change: change({ base_version: 4 }) })),
    ]
    const { user, calls } = app(`/agents/custom/${agentId}/modify`, {
      [`GET /custom-agents/${agentId}`]: () =>
        Response.json(customAgent({ version })),
      ...drafting("/custom-agents/draft", () => replies.shift()),
    })
    await ask(user, "Add a p95 trigger")
    await screen.findByText("Version 3 to 4 · not applied")
    await user.type(screen.getByLabelText("Ask for a change"), "Spend less")
    await user.click(screen.getByRole("button", { name: "Ask for the change" }))
    const alert = await screen.findByRole("alert")
    expect(alert).toHaveTextContent("Checkout watcher changed after this draft")
    expect(screen.getByRole("button", { name: "Apply" })).toBeDisabled()

    version = 4
    await user.click(within(alert).getByRole("button", { name: "Draft again" }))
    await screen.findByText("Version 4 to 5 · not applied")
    expect(must(calls("POST", "/custom-agents/draft")[2]).body).toEqual({
      time_zone: "UTC",
      request: "Add a p95 trigger\nSpend less",
      agent_id: agentId,
      base_version: 4,
    })
  })

  it("keeps the conflicted request and the earlier ones when another is typed while the alert shows", async () => {
    let version = 3
    const replies = [
      answer(draft()),
      problem(409, "version_conflict", "Moved from version 3 to 4"),
      answer(draft({ change: change({ base_version: 4 }) })),
    ]
    const { user, calls } = app(`/agents/custom/${agentId}/modify`, {
      [`GET /custom-agents/${agentId}`]: () =>
        Response.json(customAgent({ version })),
      ...drafting("/custom-agents/draft", () => replies.shift()),
    })
    await ask(user, "First")
    await screen.findByText("Version 3 to 4 · not applied")
    await user.type(screen.getByLabelText("Ask for a change"), "Second")
    await user.click(screen.getByRole("button", { name: "Ask for the change" }))
    await screen.findByRole("alert")

    version = 4
    await user.type(screen.getByLabelText("Ask for a change"), "Third")
    await user.click(screen.getByRole("button", { name: "Ask for the change" }))
    await screen.findByText("Version 4 to 5 · not applied")
    expect(calls("POST", "/custom-agents/draft")).toHaveLength(3)
    expect(must(calls("POST", "/custom-agents/draft")[2]).body).toEqual({
      time_zone: "UTC",
      request: "First\nSecond\nThird",
      agent_id: agentId,
      base_version: 4,
    })
  })

  it("keeps the first request when it conflicts and another is typed", async () => {
    let version = 3
    const replies = [
      problem(409, "version_conflict", "Moved from version 3 to 4"),
      answer(draft({ change: change({ base_version: 4 }) })),
    ]
    const { user, calls } = app(`/agents/custom/${agentId}/modify`, {
      [`GET /custom-agents/${agentId}`]: () =>
        Response.json(customAgent({ version })),
      ...drafting("/custom-agents/draft", () => replies.shift()),
    })
    await ask(user, "First")
    await screen.findByRole("alert")

    version = 4
    await ask(user, "Second")
    await screen.findByText("Version 4 to 5 · not applied")
    expect(must(calls("POST", "/custom-agents/draft")[1]).body).toEqual({
      time_zone: "UTC",
      request: "First\nSecond",
      agent_id: agentId,
      base_version: 4,
    })
  })

  it("says when earlier requests were too long to send again with the latest", async () => {
    const replies = [
      problem(409, "version_conflict", "Moved from version 3 to 4"),
      answer(draft({ change: change({ base_version: 3 }) })),
    ]
    const { user, calls } = app(`/agents/custom/${agentId}/modify`, {
      ...drafting("/custom-agents/draft", () => replies.shift()),
    })
    await user.click(await screen.findByLabelText("Describe the change"))
    await user.paste("x".repeat(1500))
    await user.click(screen.getByRole("button", { name: "Ask for the change" }))
    await screen.findByRole("alert")
    await user.click(screen.getByLabelText("Describe the change"))
    await user.paste("y".repeat(600))
    await user.click(screen.getByRole("button", { name: "Ask for the change" }))
    expect(
      await screen.findByText(
        "Only your latest request was used; the earlier ones were too long to send together."
      )
    ).toBeInTheDocument()
    expect(must(calls("POST", "/custom-agents/draft")[1]).body).toMatchObject({
      request: "y".repeat(600),
    })
  })

  it("shows why an apply was refused and keeps the draft", async () => {
    const { user } = app(`/agents/custom/${agentId}/modify`, {
      ...drafting("/custom-agents/draft", answer(draft())),
      [`POST /custom-agents/${agentId}/apply-draft`]: problem(
        409,
        "custom_agent_stopped"
      ),
    })
    await ask(user, "Add a p95 trigger")
    await user.click(await screen.findByRole("button", { name: "Apply" }))
    expect(
      await screen.findByText(
        "The owner can no longer read everything this agent is scoped to."
      )
    ).toBeInTheDocument()
    expect(screen.getByText("Version 3 to 4 · not applied")).toBeInTheDocument()
    expect(screen.getByRole("button", { name: "Apply" })).toBeEnabled()
  })

  it("discards the draft without applying anything", async () => {
    const { user, calls } = app(`/agents/custom/${agentId}/modify`, {
      ...drafting("/custom-agents/draft", answer(draft())),
    })
    await ask(user, "Add a p95 trigger")
    await user.click(await screen.findByRole("button", { name: "Discard" }))
    expect(await screen.findByLabelText("Describe the change")).toBeVisible()
    expect(
      screen.queryByRole("complementary", { name: "Modify Checkout watcher" })
    ).toBeNull()
    expect(calls("POST", `/custom-agents/${agentId}/apply-draft`)).toHaveLength(
      0
    )
  })

  it("offers no modifying of a connected agent or to a viewer, only a way back", async () => {
    app(`/agents/custom/${agentId}/modify`, {
      [`GET /custom-agents/${agentId}`]: customAgent({ a2a: connection }),
    })
    expect(
      await screen.findByText("This agent cannot be modified here")
    ).toBeInTheDocument()
    expect(
      screen.getByRole("link", { name: "Back to Checkout watcher" })
    ).toBeInTheDocument()
    expect(screen.queryByText(/one field at a time/)).toBeNull()
  })

  it("shows a viewer the same page without the composer", async () => {
    app(`/agents/custom/${agentId}/modify`, {
      [`GET /custom-agents/${agentId}`]: customAgent({ allowed_actions: [] }),
    })
    expect(
      await screen.findByText("This agent cannot be modified here")
    ).toBeInTheDocument()
    expect(screen.queryByText(/owner or an Admin/)).toBeNull()
  })

  it("draws each changed field as a marked row with the values it gives", async () => {
    const { user } = app(`/agents/custom/${agentId}/modify`, {
      ...drafting(
        "/custom-agents/draft",
        answer(
          draft({
            change: change({
              rows: [
                {
                  field: "reads",
                  state: "added",
                  before: { datasource_uids: [], folder_ids: [] },
                  after: { datasource_uids: ["prom"], folder_ids: [] },
                  trigger_id: null,
                  trigger_index: null,
                },
                {
                  field: "tools",
                  state: "changed",
                  before: ["query_range", "search_logs"],
                  after: ["query_range", "search_traces"],
                  trigger_id: null,
                  trigger_index: null,
                },
                {
                  field: "budget",
                  state: "changed",
                  before: { cost_cap_usd: 1.5, monthly_cap_usd: 40 },
                  after: { cost_cap_usd: 1.5, monthly_cap_usd: 50 },
                  trigger_id: null,
                  trigger_index: null,
                },
              ],
            }),
          })
        )
      ),
    })
    await ask(user, "Spend more and read Prometheus")
    const card = await screen.findByRole("region", {
      name: "Modify Checkout watcher",
    })
    expect(await within(card).findByText("+ Prometheus prod")).toBeVisible()
    expect(within(card).getByText("+ search_traces")).toBeVisible()
    expect(within(card).getByText("search_logs")).toHaveClass("line-through")
    expect(
      within(card).getByText("$1.50 a run, $50.00 a month")
    ).toBeInTheDocument()
    expect(
      within(card).getByRole("button", { name: "Edit reads" })
    ).toBeInTheDocument()
    expect(
      within(card).getByRole("button", { name: "Edit budget" })
    ).toBeInTheDocument()
    expect(
      within(card).queryByRole("button", { name: "Edit trigger" })
    ).toBeNull()
  })

  it("edits a new trigger in place and replays it again", async () => {
    const slower = { ...latencyRule, cooldown_seconds: 600 }
    const made = draft()
    const patchPath = `/custom-agents/drafts/${made.run_id}`
    const { user, calls } = app(`/agents/custom/${agentId}/modify`, {
      ...drafting("/custom-agents/draft", answer(made)),
      [`PATCH ${patchPath}`]: () =>
        Response.json(drafted(draft({ triggers: [errorRule, slower] }))),
    })
    await ask(user, "Add a p95 trigger")
    await user.click(
      await screen.findByRole("button", { name: "Edit trigger" })
    )
    const quiet = await screen.findByLabelText("Quiet time")
    await user.clear(quiet)
    await user.type(quiet, "10")
    await user.click(screen.getByRole("button", { name: "Done" }))
    await waitFor(() => {
      expect(calls("PATCH", patchPath)).toHaveLength(1)
    })
    expect(must(calls("PATCH", patchPath)[0]).body).toMatchObject({
      triggers: [errorRule, { kind: "rule", cooldown_seconds: 600 }],
    })
    expect(
      await screen.findByRole("button", { name: "Edit trigger" })
    ).toBeInTheDocument()
    expect(screen.queryByLabelText("Quiet time")).toBeNull()
  })

  it("edits when a schedule runs as a cron expression in a time zone", async () => {
    const made = draft({
      triggers: [errorRule, deploySchedule],
      change: change({
        add_triggers: [deploySchedule],
        remove_triggers: [],
        rows: [
          {
            field: "trigger",
            state: "added",
            before: null,
            after: deploySchedule,
            trigger_id: null,
            trigger_index: 1,
          },
        ],
      }),
    })
    const patchPath = `/custom-agents/drafts/${made.run_id}`
    const { user, calls } = app(`/agents/custom/${agentId}/modify`, {
      ...drafting("/custom-agents/draft", answer(made)),
      [`PATCH ${patchPath}`]: () => Response.json(drafted(made)),
    })
    await ask(user, "Run it at another time")
    await user.click(
      await screen.findByRole("button", { name: "Edit trigger" })
    )
    const field = await screen.findByLabelText("Cron expression")
    expect(field).toHaveValue("")
    expect(field).toHaveAccessibleDescription("Every hour")

    await user.type(field, "0 0 9 * * *")
    expect(field).toBeInvalid()
    expect(field).toHaveAccessibleDescription(
      "Use five fields: minute, hour, day of month, month and day of week."
    )
    expect(screen.getByRole("button", { name: "Done" })).toBeDisabled()

    await user.click(screen.getByRole("button", { name: "Weekdays at 09:00" }))
    expect(field).toHaveValue("0 9 * * 1-5")
    expect(field).toHaveAccessibleDescription("Every weekday at 09:00 (UTC)")
    const zone = screen.getByRole("combobox", { name: "Time zone: UTC" })
    await user.clear(zone)
    await user.type(zone, "Asia/Tokyo")
    await user.click(await screen.findByRole("option", { name: "Asia/Tokyo" }))
    await user.click(screen.getByRole("button", { name: "Done" }))
    await waitFor(() => {
      expect(calls("PATCH", patchPath)).toHaveLength(1)
    })
    expect(must(calls("PATCH", patchPath)[0]).body).toMatchObject({
      triggers: [
        errorRule,
        {
          kind: "schedule",
          schedule: { cron: "0 9 * * 1-5", time_zone: "Asia/Tokyo" },
        },
      ],
    })
  })

  it("starts a draft by hand, edits a field nobody asked to change and applies it without asking Observer", async () => {
    const renamed = started({
      number: 2,
      name: "Checkout guardian",
      change: change({
        fields: ["name"],
        add_triggers: [],
        remove_triggers: [],
        rows: [
          {
            field: "name",
            state: "changed",
            before: "Checkout watcher",
            after: "Checkout guardian",
            trigger_id: null,
            trigger_index: null,
          },
        ],
      }),
    })
    const { user, calls } = app(`/agents/custom/${agentId}/modify`, {
      [`POST /custom-agents/${agentId}/draft-change`]: startedAnswer(),
      "PATCH /custom-agents/drafts/draft-run-2": Response.json(renamed),
      [`POST /custom-agents/${agentId}/apply-draft`]: Response.json(
        customAgent({ version: 4, name: "Checkout guardian" })
      ),
    })
    await user.click(
      await screen.findByRole("button", { name: "Edit by hand" })
    )
    const card = await screen.findByRole("region", {
      name: "Modify Checkout watcher",
    })
    expect(within(card).getByRole("button", { name: "Apply" })).toBeDisabled()
    await user.click(within(card).getByRole("button", { name: "Edit name" }))
    const name = within(card).getByLabelText("Name")
    await user.clear(name)
    await user.type(name, "Checkout guardian")
    await user.click(within(card).getByRole("button", { name: "Done" }))
    await waitFor(() => {
      expect(calls("PATCH", "/custom-agents/drafts/draft-run-2")).toHaveLength(
        1
      )
    })
    expect(
      must(calls("PATCH", "/custom-agents/drafts/draft-run-2")[0]).body
    ).toEqual({ name: "Checkout guardian" })
    await user.click(await within(card).findByRole("button", { name: "Apply" }))
    await waitFor(() => {
      expect(
        calls("POST", `/custom-agents/${agentId}/apply-draft`)
      ).toHaveLength(1)
    })
    expect(
      must(calls("POST", `/custom-agents/${agentId}/apply-draft`)[0]).body
    ).toMatchObject({
      draft: { run_id: "draft-run-2", name: "Checkout guardian" },
    })
    expect(calls("POST", "/custom-agents/draft")).toHaveLength(0)
  })

  it("edits an existing trigger from Setup, replays the edited rule and applies it without asking Observer", async () => {
    const raised = { ...errorRule, rule: { ...errorRule.rule, threshold: 5 } }
    const edited = started({
      number: 2,
      triggers: [raised, deploySchedule],
      change: change({
        fields: ["triggers"],
        add_triggers: [raised],
        remove_triggers: [errorTriggerId],
        rows: [
          {
            field: "trigger",
            state: "removed",
            before: errorRule,
            after: null,
            trigger_id: errorTriggerId,
            trigger_index: null,
          },
          {
            field: "trigger",
            state: "added",
            before: null,
            after: raised,
            trigger_id: null,
            trigger_index: 0,
          },
        ],
      }),
    })
    const { user, calls } = app(`/agents/custom/${agentId}/setup`, {
      [`POST /custom-agents/${agentId}/draft-change`]: startedAnswer(),
      "PATCH /custom-agents/drafts/draft-run-2": Response.json({
        ...edited,
        window_seconds: 604800,
        backtests: [{ trigger_index: 0, backtest: replay, problem: null }],
      }),
      [`POST /custom-agents/${agentId}/apply-draft`]: Response.json(
        customAgent({ version: 4 })
      ),
    })
    const [more] = await screen.findAllByRole("button", { name: /^More for/ })
    await user.click(must(more))
    await user.click(
      await screen.findByRole("menuitem", { name: "Edit trigger" })
    )
    const panel = await screen.findByRole("complementary", {
      name: "Modify agent",
    })
    const threshold = await within(panel).findByLabelText("Threshold")
    await user.clear(threshold)
    await user.type(threshold, "5")
    await user.click(within(panel).getByRole("button", { name: "Done" }))
    await waitFor(() => {
      expect(calls("PATCH", "/custom-agents/drafts/draft-run-2")).toHaveLength(
        1
      )
    })
    expect(
      must(calls("PATCH", "/custom-agents/drafts/draft-run-2")[0]).body
    ).toMatchObject({
      triggers: [{ kind: "rule", rule: { threshold: 5 } }, deploySchedule],
    })
    expect(
      await within(panel).findByText("2 wakes in 7 days · about $0.80")
    ).toBeInTheDocument()
    await user.click(within(panel).getByRole("button", { name: "Apply" }))
    await waitFor(() => {
      expect(
        calls("POST", `/custom-agents/${agentId}/apply-draft`)
      ).toHaveLength(1)
    })
    expect(calls("POST", "/custom-agents/draft")).toHaveLength(0)
  })

  it("carries the text typed in the panel to the full page", async () => {
    const { user, router } = app(`/agents/custom/${agentId}/setup`)
    await user.click(
      await screen.findByRole("button", { name: "Modify agent" })
    )
    const panel = await screen.findByRole("complementary", {
      name: "Modify agent",
    })
    await user.type(
      within(panel).getByLabelText("Describe the change"),
      "Spend less"
    )
    await user.click(
      within(panel).getByRole("link", { name: "Open full page" })
    )
    await waitFor(() => {
      expect(router.state.location.pathname).toBe(
        `/agents/custom/${agentId}/modify`
      )
    })
    expect(await screen.findByLabelText("Describe the change")).toHaveValue(
      "Spend less"
    )
  })
})
