import { screen, waitFor, within } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { must } from "@/test/must"
import { asRole, renderApp, type Routes } from "@/test/web-app"
import { pageOf } from "@/test/paged"

const agentId = "0a1b2c3d-0000-4000-8000-0000000000c1"
const ruleId = "0a1b2c3d-0000-4000-8000-0000000000a1"
const eventId = "0a1b2c3d-0000-4000-8000-0000000000a2"
const scheduleId = "0a1b2c3d-0000-4000-8000-0000000000a3"
const runId = "0a1b2c3d-0000-4000-8000-0000000000d1"
const folderId = "0a1b2c3d-0000-4000-8000-0000000000f1"
const path = `/custom-agents/${agentId}`

function customAgent(patch: Record<string, unknown> = {}) {
  return fixture(componentSchemas.CustomAgent, {
    id: agentId,
    name: "Checkout watcher",
    owner: { kind: "user", id: "u1", name: "Ada Lovelace" },
    instructions: "Watch checkout for errors.",
    datasource_uids: [],
    folder_ids: [],
    tools: [],
    tell: { users: [], teams: [] },
    model: null,
    effort: null,
    activation: "manual",
    cost_cap_usd: 1.5,
    monthly_cap_usd: 40,
    spent_this_month_usd: 0,
    state: "active",
    state_changed_at: "2026-12-04T10:00:00Z",
    observation_id: null,
    allowed_actions: ["update", "pause", "run", "delete"],
    runs: null,
    ...patch,
  })
}

function wake(patch: Record<string, unknown> = {}) {
  return fixture(componentSchemas.CustomAgentWake, {
    id: "0a1b2c3d-0000-4000-8000-0000000000b1",
    trigger_id: ruleId,
    trigger_kind: "rule",
    fired_at: "2026-12-04T10:00:00Z",
    resolved_at: null,
    outcome: "woke",
    reason: null,
    reason_text: null,
    summary: "error_rate of checkout was 6.1, above 5",
    run_id: runId,
    hop: 0,
    ...patch,
  })
}

function trigger(patch: Record<string, unknown> = {}) {
  return fixture(componentSchemas.CustomAgentTrigger, {
    id: ruleId,
    agent_id: agentId,
    kind: "rule",
    state: "active",
    cooldown_seconds: 1800,
    event: null,
    rule: {
      datasource_uid: "prom",
      signal: "error_rate",
      service: "checkout",
      comparison: "above",
      threshold: 5,
      hold_seconds: 300,
      interval_seconds: 60,
    },
    schedule: null,
    rule_status: {
      state: "firing",
      since: "2026-12-04T10:00:00Z",
      value: 6.1,
      checked_at: "2026-12-04T10:05:00Z",
    },
    next_due_at: null,
    last_woke_at: "2026-12-04T10:00:00Z",
    last_firing: wake({ resolved_at: "2026-12-04T10:30:00Z" }),
    created_at: "2026-12-01T10:00:00Z",
    updated_at: "2026-12-01T10:00:00Z",
    ...patch,
  })
}

const eventTrigger = trigger({
  id: eventId,
  kind: "event",
  state: "paused",
  rule: null,
  rule_status: null,
  event: {
    types: ["dashboard.version_created", "dashboard.moved"],
    folder_id: folderId,
  },
  last_firing: wake({
    id: "0a1b2c3d-0000-4000-8000-0000000000b2",
    trigger_id: eventId,
    trigger_kind: "event",
    outcome: "refused",
    reason: "cooldown",
    reason_text: "It woke 6 minutes ago and is quiet for 30 minutes.",
    summary: "dashboard.version_created on dashboard 9f2",
    run_id: null,
  }),
})

const scheduleTrigger = trigger({
  id: scheduleId,
  kind: "schedule",
  rule: null,
  rule_status: null,
  schedule: { interval_seconds: 600 },
  cooldown_seconds: 0,
  last_firing: null,
})

function app(routes: Routes = {}, role = asRole("editor")) {
  return renderApp(`/agents/custom/${agentId}/setup`, {
    principal: role,
    routes: {
      [`GET ${path}`]: customAgent(),
      [`GET ${path}/triggers`]: {
        triggers: [trigger(), eventTrigger, scheduleTrigger],
      },
      "GET /folders": {
        folders: [
          fixture(componentSchemas.Folder, { id: folderId, title: "Checkout" }),
        ],
      },
      "GET /datasources": pageOf("datasources", [
        fixture(componentSchemas.DatasourceStatus, {
          uid: "prom",
          name: "Prometheus prod",
          type: "prometheus",
        }),
      ]),
      ...routes,
    },
  })
}

async function rowOf(sentence: string) {
  const node = await screen.findByText(sentence)
  return within(must(node.closest("li") ?? undefined))
}

async function pick(
  user: { click: (element: Element) => Promise<void> },
  row: Awaited<ReturnType<typeof rowOf>>,
  item: string
) {
  await user.click(row.getByRole("button", { name: /^More for / }))
  await user.click(await screen.findByRole("menuitem", { name: item }))
}

afterEach(() => {
  vi.unstubAllGlobals()
})

describe("Triggers on the custom agent page", () => {
  it("lists each trigger as a sentence with its state, rule status and last firing", async () => {
    app()
    const rule = await rowOf("Error rate of checkout above 5% for 5 minutes")
    expect(rule.getByText(/^Rule/)).toBeInTheDocument()
    expect(rule.getByText("Firing")).toBeInTheDocument()
    expect(rule.getByText(/^Woke/)).toHaveTextContent(/back to normal/)
    expect(rule.getByText("quiet 30 minutes after a wake")).toBeInTheDocument()
    expect(rule.getByRole("switch", { name: /^On: / })).toBeChecked()

    const event = await rowOf("Version saved, Dashboard moved in Checkout")
    expect(event.getByText("Paused")).toBeInTheDocument()
    expect(event.getByRole("switch", { name: /^On: / })).not.toBeChecked()

    const schedule = await rowOf("Every 10 minutes")
    expect(schedule.getByText("Not fired yet")).toBeInTheDocument()
    expect(
      schedule.getByText("wakes every time it matches")
    ).toBeInTheDocument()
  })

  it("shows why a wake was refused, in the server's words", async () => {
    app()
    const event = await rowOf("Version saved, Dashboard moved in Checkout")
    expect(event.getByText(/^Not woken/)).toBeInTheDocument()
    expect(
      event.getByText("It woke 6 minutes ago and is quiet for 30 minutes.")
    ).toBeInTheDocument()
  })

  it("pauses and resumes a trigger", async () => {
    const { user, calls } = app({
      [`PATCH ${path}/triggers/${ruleId}`]: trigger({ state: "paused" }),
      [`PATCH ${path}/triggers/${eventId}`]: eventTrigger,
    })
    const rule = await rowOf("Error rate of checkout above 5% for 5 minutes")
    await user.click(rule.getByRole("switch", { name: /^On: / }))
    await waitFor(() => {
      expect(calls("PATCH", `${path}/triggers/${ruleId}`)).toHaveLength(1)
    })
    expect(must(calls("PATCH", `${path}/triggers/${ruleId}`)[0]).body).toEqual({
      state: "paused",
    })
    const event = await rowOf("Version saved, Dashboard moved in Checkout")
    await user.click(event.getByRole("switch", { name: /^On: / }))
    await waitFor(() => {
      expect(calls("PATCH", `${path}/triggers/${eventId}`)).toHaveLength(1)
    })
    expect(must(calls("PATCH", `${path}/triggers/${eventId}`)[0]).body).toEqual(
      {
        state: "active",
      }
    )
  })

  it("deletes a trigger after a confirmation", async () => {
    const { user, calls } = app({
      [`DELETE ${path}/triggers/${scheduleId}`]: null,
    })
    const schedule = await rowOf("Every 10 minutes")
    await pick(user, schedule, "Delete trigger")
    const dialog = await screen.findByRole("alertdialog")
    await user.click(
      within(dialog).getByRole("button", { name: "Delete trigger" })
    )
    await waitFor(() => {
      expect(calls("DELETE", `${path}/triggers/${scheduleId}`)).toHaveLength(1)
    })
  })

  it("offers a Viewer no way to change a trigger", async () => {
    app(
      { [`GET ${path}`]: customAgent({ allowed_actions: [] }) },
      asRole("viewer")
    )
    await screen.findByText("Every 10 minutes")
    expect(screen.queryByRole("switch", { name: /^On: / })).toBeNull()
    expect(screen.queryByRole("button", { name: /^More for / })).toBeNull()
  })

  it("says so when nothing wakes the agent and offers no way to add one", async () => {
    app({ [`GET ${path}/triggers`]: { triggers: [] } })
    expect(await screen.findByText("Nothing wakes it yet")).toBeInTheDocument()
    expect(screen.queryByRole("button", { name: "Add trigger" })).toBeNull()
  })

  it("offers Edit and Delete in a trigger's menu", async () => {
    const { user } = app()
    const schedule = await rowOf("Every 10 minutes")
    await user.click(schedule.getByRole("button", { name: /^More for / }))
    expect(await screen.findAllByRole("menuitem")).toHaveLength(2)
    expect(
      screen.getByRole("menuitem", { name: "Edit trigger" })
    ).toBeInTheDocument()
    expect(
      screen.getByRole("menuitem", { name: "Delete trigger" })
    ).toBeInTheDocument()
  })

  it("names each trigger's controls by its sentence and returns focus to its menu", async () => {
    const { user } = app()
    const schedule = await rowOf("Every 10 minutes")
    expect(
      schedule.getByRole("switch", { name: "On: Every 10 minutes" })
    ).toBeInTheDocument()
    await pick(user, schedule, "Delete trigger")
    const dialog = await screen.findByRole("alertdialog")
    await user.click(within(dialog).getByRole("button", { name: "Cancel" }))
    await waitFor(() => {
      expect(
        schedule.getByRole("button", { name: "More for Every 10 minutes" })
      ).toHaveFocus()
    })
  })
})
