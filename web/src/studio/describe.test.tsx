import { act, render, screen, waitFor, within } from "@testing-library/react"
import { toast } from "sonner"
import { afterEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { draftJob, drafting, draftJobId } from "@/test/drafts"
import { must } from "@/test/must"
import { ada, asRole, problem, renderApp, type Routes } from "@/test/web-app"
import { pageOf } from "@/test/paged"
import { Request } from "./describe-transcript"

const agentId = "0a1b2c3d-0000-4000-8000-0000000000c1"
const otherId = "0a1b2c3d-0000-4000-8000-0000000000c2"
const runId = "0a1b2c3d-0000-4000-8000-0000000000d1"
const newAgentPlace = `observebase-draft-agent:${ada.id}`
const teamId = "0a1b2c3d-0000-4000-8000-0000000000e1"
const you = { kind: "user", id: "u1", name: "Ada Lovelace" }

const rule = {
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

function draft(patch: Record<string, unknown> = {}) {
  return fixture(componentSchemas.CustomAgentDraft, {
    run_id: runId,
    number: 1,
    name: "Checkout watcher",
    instructions: "Watch checkout for 5xx errors.",
    datasource_uids: ["prom"],
    folder_ids: [],
    tools: ["query_range"],
    triggers: [rule],
    cost_cap_usd: 1.5,
    monthly_cap_usd: 40,
    acts_as: { kind: "user", id: "u1", name: "Ada Lovelace" },
    writes_to: { observation_title: "Checkout watcher" },
    changed: [],
    left_out: [],
    ...patch,
  })
}

function answer(made: ReturnType<typeof draft> | null) {
  return Response.json(
    fixture(componentSchemas.CustomAgentDraftResult, {
      draft: made,
      existing: [],
    })
  )
}

function backtest(patch: Record<string, unknown> = {}) {
  return Response.json(
    fixture(componentSchemas.CustomAgentTriggerBacktest, {
      kind: "rule",
      from: "2026-11-27T10:00:00Z",
      to: "2026-12-04T10:00:00Z",
      matching: 3,
      would_wake: 3,
      truncated: false,
      no_data: false,
      series: [],
      threshold: 2,
      estimated_spend_usd: null,
      upper_bound_spend_usd: 4.5,
      ...patch,
    })
  )
}

function agentInfo(available: boolean) {
  return fixture(componentSchemas.AgentInfo, { available })
}

const customAgent = fixture(componentSchemas.CustomAgent, {
  id: agentId,
  name: "Checkout watcher",
  owner: { kind: "user", id: "u1", name: "Ada Lovelace" },
  tell: { users: [], teams: [] },
  runs: null,
  allowed_actions: ["update"],
})

function app(url: string, routes: Routes = {}, role = asRole("editor")) {
  return renderApp(url, {
    principal: role,
    routes: {
      "GET /custom-agent-tools": { tools: [] },
      "GET /datasources": pageOf("datasources", [
        fixture(componentSchemas.DatasourceStatus, {
          uid: "prom",
          name: "Prometheus prod",
          type: "prometheus",
        }),
      ]),
      "POST /custom-agents/backtest": backtest(),
      "GET /agent": Response.json(agentInfo(true)),
      ...routes,
    },
  })
}

async function describeIt(
  user: ReturnType<typeof app>["user"],
  request: string
) {
  await user.type(await screen.findByLabelText("Describe the agent"), request)
  await user.click(screen.getByRole("button", { name: "Draft the agent" }))
}

afterEach(() => {
  vi.unstubAllGlobals()
  localStorage.clear()
})

function draftPanel(name: string) {
  return screen.findByRole("complementary", { name })
}

describe("Describe on the new agent page", () => {
  it.each(["viewer", "commenter"] as const)(
    "tells a %s who can create an agent instead of taking a description",
    async (role) => {
      app("/agents/new", {}, asRole(role))
      expect(
        await screen.findByText("Only Editors and Admins can create an agent.")
      ).toBeVisible()
      expect(screen.queryByLabelText("Describe the agent")).toBeNull()
    }
  )

  it("shows every row as not set until the first draft, then the draft, and saves nothing", async () => {
    const { user, calls } = app("/agents/new", {
      ...drafting("/custom-agents/draft", answer(draft())),
    })
    const empty = await draftPanel("New agent")
    expect(within(empty).getAllByText("Not set")).toHaveLength(6)
    expect(within(empty).getByText("No triggers yet")).toBeInTheDocument()
    expect(
      within(empty).getByRole("button", { name: "Save agent" })
    ).toBeDisabled()
    expect(within(empty).queryByRole("button", { name: "Discard" })).toBeNull()
    await describeIt(user, "Watch checkout for 5xx errors")

    const panel = await draftPanel("Checkout watcher")
    expect(within(panel).getByText("Draft 1 · not saved")).toBeInTheDocument()
    expect(
      within(panel).getByText("Watch checkout for 5xx errors.")
    ).toBeInTheDocument()
    expect(within(panel).getByText("Prometheus prod")).toBeInTheDocument()
    expect(within(panel).getByText("query_range")).toBeInTheDocument()
    expect(
      within(panel).getByText("Error rate of checkout above 2% for 5 minutes")
    ).toBeInTheDocument()
    expect(
      within(panel).getByText(/\$1\.50 a run, \$40\.00 a month/)
    ).toBeVisible()
    expect(within(panel).queryByText("Not set")).toBeNull()
    expect(screen.getByText("Drafted Checkout watcher.")).toBeInTheDocument()
    expect(must(calls("POST", "/custom-agents/draft")[0]).body).toEqual({
      time_zone: "UTC",
      request: "Watch checkout for 5xx errors",
    })
    expect(calls("POST", "/custom-agents")).toHaveLength(0)
  })

  it("dates Observer's reply and states the backtest the draft came with", async () => {
    const { user } = app("/agents/new", {
      ...drafting(
        "/custom-agents/draft",
        Response.json(
          fixture(componentSchemas.CustomAgentDraftResult, {
            draft: draft(),
            existing: [],
            window_seconds: 604800,
            backtests: [
              {
                trigger_index: 0,
                problem: null,
                backtest: fixture(componentSchemas.CustomAgentTriggerBacktest, {
                  would_wake: 4,
                  estimated_spend_usd: 1.4,
                  upper_bound_spend_usd: 2,
                }),
              },
            ],
          })
        )
      ),
    })
    await describeIt(user, "Watch checkout")
    const reply = await screen.findByText(
      "Drafted Checkout watcher. In the last 7 days it would have woken 4 times, for about $1.40."
    )
    expect(reply.nextElementSibling).toHaveTextContent(/^\d{2}:\d{2}$/)
  })

  it("replays each rule over seven days without starting a run", async () => {
    const { user, calls } = app("/agents/new", {
      ...drafting("/custom-agents/draft", answer(draft())),
    })
    await describeIt(user, "Watch checkout")
    expect(
      await screen.findByText("3 wakes in 7 days · up to $4.50")
    ).toBeInTheDocument()
    const sent = must(calls("POST", "/custom-agents/backtest")[0])
    expect(sent.body).toEqual({
      trigger: rule,
      datasource_uids: ["prom"],
      cost_cap_usd: 1.5,
    })
    expect(sent.search.get("window_seconds")).toBe("604800")
    expect(calls("POST", "/custom-agents")).toHaveLength(0)
    expect(calls("POST", "/runs/requests")).toHaveLength(0)
  })

  it("re-runs every trigger's backtest over the picked range", async () => {
    const { user, calls } = app("/agents/new", {
      ...drafting("/custom-agents/draft", answer(draft())),
    })
    await describeIt(user, "Watch checkout")
    const panel = await draftPanel("Checkout watcher")
    await within(panel).findByText("3 wakes in 7 days · up to $4.50")
    await user.click(
      within(panel).getByRole("combobox", { name: "Backtest range" })
    )
    await user.click(
      await screen.findByRole("option", { name: "Last 30 days" })
    )
    expect(calls("POST", "/custom-agents/backtest")).toHaveLength(1)
    await user.click(within(panel).getByRole("button", { name: "Backtest" }))
    await waitFor(() => {
      expect(
        calls("POST", "/custom-agents/backtest").map((c) =>
          c.search.get("window_seconds")
        )
      ).toEqual(["604800", "2592000"])
    })
    await waitFor(() => {
      expect(
        within(panel).getByRole("button", { name: "Backtest" })
      ).toBeEnabled()
    })
    await user.click(within(panel).getByRole("button", { name: "Backtest" }))
    await waitFor(() => {
      expect(
        calls("POST", "/custom-agents/backtest").map((c) =>
          c.search.get("window_seconds")
        )
      ).toEqual(["604800", "2592000", "2592000"])
    })
  })

  it("says so when a rule cannot be replayed", async () => {
    const { user } = app("/agents/new", {
      ...drafting("/custom-agents/draft", answer(draft())),
      "POST /custom-agents/backtest": problem(
        422,
        "invalid_trigger",
        "The rule could not be read"
      ),
    })
    await describeIt(user, "Watch checkout")
    expect(
      await screen.findByText(/Could not replay this trigger/)
    ).toBeInTheDocument()
  })

  it("sends the draft back with a change and names what moved", async () => {
    const replies = [
      answer(draft()),
      answer(
        draft({
          number: 2,
          changed: ["triggers"],
          triggers: [{ ...rule, rule: { ...rule.rule, threshold: 3 } }],
        })
      ),
    ]
    const { user, calls } = app("/agents/new", {
      ...drafting("/custom-agents/draft", () => replies.shift()),
    })
    await describeIt(user, "Watch checkout")
    await screen.findByText("Draft 1 · not saved")
    await user.type(
      screen.getByLabelText("Ask for a change"),
      "Only wake at 3%"
    )
    await user.click(screen.getByRole("button", { name: "Ask for the change" }))

    await screen.findByText("Draft 2 · not saved")
    const panel = await draftPanel("Checkout watcher")
    expect(
      within(panel).getByText("Error rate of checkout above 3% for 5 minutes")
    ).toBeInTheDocument()
    expect(screen.getByText("Drafted Checkout watcher.")).toBeInTheDocument()
    expect(
      screen.getByText("Made draft 2. Changed: triggers.")
    ).toBeInTheDocument()
    expect(must(calls("POST", "/custom-agents/draft")[1]).body).toMatchObject({
      request: "Only wake at 3%",
      previous: { number: 1, name: "Checkout watcher" },
    })
  })

  it("recalls the request it drafted from with the up arrow", async () => {
    const { user } = app("/agents/new", {
      ...drafting("/custom-agents/draft", answer(draft())),
    })
    await describeIt(user, "Watch checkout")
    await screen.findByText("Draft 1 · not saved")
    const change = screen.getByLabelText("Ask for a change")
    await user.click(change)
    await user.keyboard("{ArrowUp}")
    expect(change).toHaveValue("Watch checkout")
    await user.keyboard("{ArrowDown}")
    expect(change).toHaveValue("")
  })

  it("saves the stored draft through create, by its run", async () => {
    const { user, calls, router } = app("/agents/new", {
      ...drafting("/custom-agents/draft", answer(draft())),
      "POST /custom-agents": customAgent,
      [`GET /custom-agents/${agentId}`]: customAgent,
    })
    await describeIt(user, "Watch checkout")
    await user.click(await screen.findByRole("button", { name: "Save agent" }))
    await waitFor(() => {
      expect(calls("POST", "/custom-agents")).toHaveLength(1)
    })
    expect(must(calls("POST", "/custom-agents")[0]).body).toEqual({
      draft_run_id: runId,
    })
    await waitFor(() => {
      expect(router.state.location.pathname).toBe(
        `/agents/custom/${agentId}/setup`
      )
    })
  })

  it("saves the agent with its observation in the folder that was picked", async () => {
    const folder = {
      general: false,
      personal: false,
      own: false,
      permissions: { edit: true },
    }
    const { user, calls } = app("/agents/new", {
      ...drafting("/custom-agents/draft", answer(draft())),
      "GET /folders": {
        folders: [
          fixture(componentSchemas.Folder, {
            ...folder,
            id: "00000000-0000-4000-8000-0000000000f1",
            title: "Payments",
          }),
        ],
      },
      "POST /custom-agents": customAgent,
      [`GET /custom-agents/${agentId}`]: customAgent,
    })
    await describeIt(user, "Watch checkout")
    const picker = await screen.findByLabelText("Folder for its observation")
    expect(picker).toHaveAccessibleDescription(
      "The agent keeps what it finds in an observation. Choose a shared folder so that your team can read it."
    )
    await user.click(picker)
    await user.click(await screen.findByRole("option", { name: "Payments" }))
    expect(picker).toHaveAccessibleDescription(
      "Everyone who can open Payments can read what the agent finds."
    )
    await user.click(screen.getByRole("button", { name: "Save agent" }))
    await waitFor(() => {
      expect(calls("POST", "/custom-agents")).toHaveLength(1)
    })
    expect(must(calls("POST", "/custom-agents")[0]).body).toEqual({
      draft_run_id: runId,
      observation_folder_id: "00000000-0000-4000-8000-0000000000f1",
    })
  })

  it.each<[("active" | "paused")[], string]>([
    [["paused"], "Saved. Its trigger is off - turn it on under Wakes on."],
    [
      ["paused", "active", "paused"],
      "Saved. 2 of its triggers are off - turn them on under Wakes on.",
    ],
  ])("says after a save when triggers %j are off", async (states, said) => {
    const { user } = app("/agents/new", {
      ...drafting("/custom-agents/draft", answer(draft())),
      "POST /custom-agents": customAgent,
      [`GET /custom-agents/${agentId}`]: customAgent,
      [`GET /custom-agents/${agentId}/triggers`]: {
        triggers: states.map((state) =>
          fixture(componentSchemas.CustomAgentTrigger, { state })
        ),
      },
    })
    await describeIt(user, "Watch checkout")
    await user.click(await screen.findByRole("button", { name: "Save agent" }))
    expect(await screen.findByText(said)).toBeInTheDocument()
  })

  it("says nothing more after a save when every trigger is on", async () => {
    const said = vi.spyOn(toast, "success")
    const { user, calls } = app("/agents/new", {
      ...drafting("/custom-agents/draft", answer(draft())),
      "POST /custom-agents": customAgent,
      [`GET /custom-agents/${agentId}`]: customAgent,
      [`GET /custom-agents/${agentId}/triggers`]: {
        triggers: [
          fixture(componentSchemas.CustomAgentTrigger, { state: "active" }),
        ],
      },
    })
    await describeIt(user, "Watch checkout")
    await user.click(await screen.findByRole("button", { name: "Save agent" }))
    await waitFor(() => {
      expect(
        calls("GET", `/custom-agents/${agentId}/triggers`).length
      ).toBeGreaterThan(0)
    })
    await screen.findByRole("heading", { name: "Wakes on" })
    expect(said).not.toHaveBeenCalled()
    said.mockRestore()
  })

  it("shows why a save was refused and keeps the draft", async () => {
    const { user } = app("/agents/new", {
      ...drafting("/custom-agents/draft", answer(draft())),
      "POST /custom-agents": problem(409, "custom_agent_name_taken", "Taken"),
    })
    await describeIt(user, "Watch checkout")
    await user.click(await screen.findByRole("button", { name: "Save agent" }))
    expect(
      await screen.findByText("Another custom agent already has this name.")
    ).toBeInTheDocument()
    expect(screen.getByText("Draft 1 · not saved")).toBeInTheDocument()
  })

  it("discards the draft", async () => {
    const { user } = app("/agents/new", {
      ...drafting("/custom-agents/draft", answer(draft())),
    })
    await describeIt(user, "Watch checkout")
    await user.click(await screen.findByRole("button", { name: "Discard" }))
    const panel = await draftPanel("New agent")
    expect(within(panel).getAllByText("Not set")).toHaveLength(6)
    expect(screen.getByLabelText("Describe the agent")).toBeInTheDocument()
  })

  it("finds the draft again after leaving, until it is discarded", async () => {
    const routes = drafting("/custom-agents/draft", answer(draft()))
    const { user, router } = app("/agents/new", routes)
    await describeIt(user, "Watch checkout")
    await screen.findByText("Draft 1 · not saved")
    await router.navigate({ to: "/agents" })
    await router.navigate({ to: "/agents/new" })
    const panel = await draftPanel("Checkout watcher")
    expect(within(panel).getByText("Draft 1 · not saved")).toBeInTheDocument()
    expect(screen.getByText("Watch checkout")).toBeInTheDocument()

    await user.click(within(panel).getByRole("button", { name: "Discard" }))
    await router.navigate({ to: "/agents" })
    await router.navigate({ to: "/agents/new" })
    expect(await screen.findByText("What should it watch?")).toBeInTheDocument()
  })

  it("shows a draft that is still being written after a reload, and lets the person cancel it", async () => {
    const pending = drafting("/custom-agents/draft", new Promise(() => {}))
    const first = app("/agents/new", pending)
    await describeIt(first.user, "Watch checkout")
    await waitFor(() =>
      expect(first.calls("GET", `/drafts/${draftJobId}`)).toHaveLength(1)
    )
    expect(localStorage.getItem(newAgentPlace)).toContain(draftJobId)
    first.unmount()

    const { user, calls } = app("/agents/new", {
      ...pending,
      [`GET /drafts/${draftJobId}`]: Response.json(
        draftJob({ kind: "agent", state: "running", request: "Watch checkout" })
      ),
    })
    expect(
      await screen.findByText("Observer is drafting the agent.")
    ).toBeInTheDocument()
    expect(screen.getByText("Watch checkout")).toBeInTheDocument()
    expect(screen.queryByText("What should it watch?")).toBeNull()

    await user.click(screen.getByRole("button", { name: "Cancel" }))
    expect(screen.queryByText("Observer is drafting the agent.")).toBeNull()
    await waitFor(() =>
      expect(calls("DELETE", `/drafts/${draftJobId}`)).toHaveLength(1)
    )
    expect(localStorage.getItem(newAgentPlace)).toBeNull()
  })

  it("offers to build a new one after a reload, with the draft it revises", async () => {
    localStorage.setItem(
      newAgentPlace,
      JSON.stringify({ id: draftJobId, over: "" })
    )
    const { user, calls } = app("/agents/new", {
      ...drafting("/custom-agents/draft", answer(draft({ number: 2 }))),
      [`GET /drafts/${draftJobId}`]: Response.json(
        draftJob({
          kind: "agent",
          state: "succeeded",
          request: "Watch checkout",
          finished_at: "2026-12-04T10:00:09Z",
          previous: draft(),
          agent: {
            draft: null,
            existing: [
              fixture(componentSchemas.ExistingCustomAgent, {
                id: otherId,
                name: "Checkout guard",
              }),
            ],
            window_seconds: 604800,
            backtests: [],
          },
        })
      ),
    })
    await user.click(
      await screen.findByRole("button", { name: "Build a new one anyway" })
    )
    await waitFor(() =>
      expect(must(calls("POST", "/custom-agents/draft")[0]).body).toMatchObject(
        {
          request: "Watch checkout",
          build_new: true,
          previous: { name: "Checkout watcher" },
        }
      )
    )
  })

  it("names what it left out", async () => {
    const { user } = app("/agents/new", {
      ...drafting(
        "/custom-agents/draft",
        answer(
          draft({ left_out: ["datasource secret", "tool create_dashboard"] })
        )
      ),
    })
    await describeIt(user, "Watch checkout")
    expect(
      await screen.findByText(
        "Left out: datasource secret, tool create_dashboard"
      )
    ).toBeInTheDocument()
  })

  it("shows a custom agent that already watches this and builds a new one only when asked", async () => {
    const replies = [
      Response.json(
        fixture(componentSchemas.CustomAgentDraftResult, {
          draft: null,
          existing: [
            {
              id: otherId,
              name: "Checkout health",
              state: "active",
              trigger_kind: "rule",
            },
          ],
        })
      ),
      answer(draft()),
    ]
    const { user, calls } = app("/agents/new", {
      ...drafting("/custom-agents/draft", () => replies.shift()),
    })
    await describeIt(user, "Watch checkout")
    const existing = await screen.findByRole("region", {
      name: "Custom agents that already watch this",
    })
    expect(
      within(existing).getByRole("link", { name: "Checkout health" })
    ).toHaveAttribute("href", `/agents/custom/${otherId}`)
    expect(screen.queryByText("Draft 1 · not saved")).toBeNull()

    await user.click(
      within(existing).getByRole("button", { name: "Build a new one anyway" })
    )
    expect(await screen.findByText("Draft 1 · not saved")).toBeInTheDocument()
    expect(calls("POST", "/custom-agents/draft").map((c) => c.body)).toEqual([
      { request: "Watch checkout", time_zone: "UTC" },
      { request: "Watch checkout", time_zone: "UTC", build_new: true },
    ])
  })

  it("keeps the build-new choice with the draft, so a change is not checked again", async () => {
    const existingResult = Response.json(
      fixture(componentSchemas.CustomAgentDraftResult, {
        draft: null,
        existing: [
          {
            id: otherId,
            name: "Checkout health",
            state: "active",
            trigger_kind: "rule",
          },
        ],
      })
    )
    const replies = [
      existingResult,
      answer(draft({ build_new: true })),
      answer(draft({ number: 2, build_new: true, changed: ["budget"] })),
    ]
    const { user, calls } = app("/agents/new", {
      ...drafting("/custom-agents/draft", () => replies.shift()),
    })
    await describeIt(user, "Watch checkout")
    await user.click(
      await screen.findByRole("button", { name: "Build a new one anyway" })
    )
    await screen.findByText("Draft 1 · not saved")
    await user.type(screen.getByLabelText("Ask for a change"), "Spend less")
    await user.click(screen.getByRole("button", { name: "Ask for the change" }))
    await screen.findByText("Draft 2 · not saved")

    const sent = calls("POST", "/custom-agents/draft").map((c) => c.body)
    expect(sent[2]).toMatchObject({
      request: "Spend less",
      previous: { build_new: true },
    })
    expect(sent[2]).not.toHaveProperty("build_new")
  })

  it("shows the reason when the request cannot become an agent", async () => {
    const { user } = app("/agents/new", {
      ...drafting(
        "/custom-agents/draft",
        problem(422, "cannot_draft", "Nothing here says what to watch.")
      ),
    })
    await describeIt(user, "hi")
    expect(
      await screen.findByText("Nothing here says what to watch.")
    ).toBeInTheDocument()
    expect(screen.queryByText(/not saved/)).toBeNull()
  })

  it("shows the composer's no-model note instead of a composer when no model is connected", async () => {
    app("/agents/new", { "GET /agent": Response.json(agentInfo(false)) })
    expect(
      await screen.findByText("No model is connected.")
    ).toBeInTheDocument()
    expect(screen.queryByLabelText("Describe the agent")).toBeNull()
  })

  it("keeps a request while the agent is still loading and sends it once it is ready", async () => {
    let ready: (response: Response) => void = () => undefined
    const { user, calls } = app("/agents/new", {
      ...drafting("/custom-agents/draft", answer(draft())),
      "GET /agent": () =>
        new Promise<Response>((resolve) => {
          ready = resolve
        }),
    })
    await describeIt(user, "Watch checkout")
    expect(
      await screen.findByText("Sending when the agent is ready")
    ).toBeVisible()
    expect(calls("POST", "/custom-agents/draft")).toHaveLength(0)
    act(() => ready(Response.json(agentInfo(true))))
    await waitFor(() =>
      expect(calls("POST", "/custom-agents/draft")).toHaveLength(1)
    )
  })

  it("says the agent could not be reached and sends nothing", async () => {
    const { user, calls } = app("/agents/new", {
      "GET /agent": problem(500, "internal", "boom"),
    })
    await user.type(await screen.findByLabelText("Describe the agent"), "Watch")
    await user.click(screen.getByRole("button", { name: "Draft the agent" }))
    expect(
      await screen.findByText(/Could not reach the agent, so nothing was sent/)
    ).toBeInTheDocument()
    expect(calls("POST", "/custom-agents/draft")).toHaveLength(0)
  })

  it("says Observer cannot draft when the server has no model", async () => {
    const { user } = app("/agents/new", {
      "POST /custom-agents/draft": problem(
        503,
        "agent_unavailable",
        "No model is configured on this server, so Ask is off."
      ),
    })
    await describeIt(user, "Watch checkout")
    expect(
      await screen.findByText(
        "No model is connected, so Observer cannot draft an agent."
      )
    ).toBeInTheDocument()
  })

  it("asks for a request before it drafts and offers starters", async () => {
    const { user, calls } = app("/agents/new")
    await user.click(
      await screen.findByRole("button", { name: "Draft the agent" })
    )
    expect(
      await screen.findByText("Say what the agent should watch first.")
    ).toBeInTheDocument()
    expect(calls("POST", "/custom-agents/draft")).toHaveLength(0)
    await user.click(
      screen.getByRole("button", {
        name: "Check cart health every night at 02:00",
      })
    )
    expect(screen.getByLabelText("Describe the agent")).toHaveValue(
      "Check cart health every night at 02:00"
    )
  })
})

describe("Editing the draft in place", () => {
  const patchPath = `/custom-agents/drafts/${runId}`
  const patchRoute = `PATCH ${patchPath}`

  function edited(patch: Record<string, unknown>) {
    return Response.json(draft({ number: 2, edited_by: you, ...patch }))
  }

  async function open(routes: Routes) {
    const made = app("/agents/new", {
      ...drafting("/custom-agents/draft", answer(draft())),
      ...routes,
    })
    await describeIt(made.user, "Watch checkout")
    const panel = await draftPanel("Checkout watcher")
    return { ...made, panel }
  }

  it("edits Instructions in place and shows the new draft as edited by you", async () => {
    const { user, calls, panel } = await open({
      [patchRoute]: edited({
        instructions: "Watch checkout for 5xx and latency.",
        changed: ["instructions"],
      }),
    })
    await user.click(
      within(panel).getByRole("button", { name: "Edit instructions" })
    )
    const field = within(panel).getByRole("textbox", {
      name: "What to watch and when to report",
    })
    expect(field).toHaveValue("Watch checkout for 5xx errors.")
    await user.clear(field)
    await user.type(field, "Watch checkout for 5xx and latency.")
    await user.click(within(panel).getByRole("button", { name: "Done" }))

    expect(
      await within(panel).findByText("Draft 2 · edited by you · not saved")
    ).toBeInTheDocument()
    expect(
      within(panel).getByText("Watch checkout for 5xx and latency.")
    ).toBeInTheDocument()
    expect(within(panel).queryByRole("textbox")).toBeNull()
    expect(must(calls("PATCH", patchPath)[0]).body).toEqual({
      instructions: "Watch checkout for 5xx and latency.",
    })
    expect(calls("POST", "/custom-agents")).toHaveLength(0)
  })

  it("closes an editor with Cancel, or with Done on no change, and sends nothing", async () => {
    const { user, calls, panel } = await open({ [patchRoute]: edited({}) })
    await user.click(
      within(panel).getByRole("button", { name: "Edit instructions" })
    )
    await user.type(
      within(panel).getByRole("textbox", {
        name: "What to watch and when to report",
      }),
      " more"
    )
    await user.click(within(panel).getByRole("button", { name: "Cancel" }))
    expect(
      within(panel).getByText("Watch checkout for 5xx errors.")
    ).toBeInTheDocument()

    await user.click(within(panel).getByRole("button", { name: "Edit budget" }))
    await user.click(within(panel).getByRole("button", { name: "Done" }))
    expect(within(panel).getByText("$1.50 a run, $40.00 a month")).toBeVisible()
    expect(calls("PATCH", patchPath)).toHaveLength(0)
  })

  it("removes a read and keeps the rest", async () => {
    const { user, calls, panel } = await open({
      [patchRoute]: edited({ datasource_uids: [], changed: ["datasources"] }),
    })
    await user.click(within(panel).getByRole("button", { name: "Edit reads" }))
    await user.click(
      within(panel).getByRole("button", { name: "Remove Prometheus prod" })
    )
    await user.click(within(panel).getByRole("button", { name: "Done" }))
    expect(
      await within(panel).findByText("Everything you can read")
    ).toBeInTheDocument()
    expect(must(calls("PATCH", patchPath)[0]).body).toEqual({
      datasource_uids: [],
      folder_ids: [],
    })
  })

  it("adds a tool from the picker", async () => {
    const { user, calls, panel } = await open({
      "GET /custom-agent-tools": {
        tools: [
          { name: "query_range", description: "Query metrics" },
          { name: "search_logs", description: "Search logs" },
        ],
      },
      [patchRoute]: edited({
        tools: ["query_range", "search_logs"],
        changed: ["tools"],
      }),
    })
    await user.click(within(panel).getByRole("button", { name: "Edit tools" }))
    await user.click(within(panel).getByRole("combobox", { name: "Tools" }))
    await user.click(await screen.findByRole("option", { name: "search_logs" }))
    await user.keyboard("{Escape}")
    await user.click(within(panel).getByRole("button", { name: "Done" }))
    expect(await within(panel).findByText("search_logs")).toBeInTheDocument()
    expect(must(calls("PATCH", patchPath)[0]).body).toEqual({
      tools: ["query_range", "search_logs"],
    })
  })

  it("picks a team to tell", async () => {
    const { user, calls, panel } = await open({
      "GET /teams": {
        teams: [
          fixture(componentSchemas.Team, { id: teamId, name: "Checkout team" }),
        ],
        next_cursor: null,
      },
      [patchRoute]: edited({ tell_team_ids: [teamId], changed: ["tell"] }),
    })
    expect(within(panel).getByText("No one")).toBeInTheDocument()
    await user.click(within(panel).getByRole("button", { name: "Edit tell" }))
    await user.click(within(panel).getByRole("combobox", { name: "Tell" }))
    await user.click(
      await screen.findByRole("option", { name: "Checkout team" })
    )
    await user.keyboard("{Escape}")
    await user.click(within(panel).getByRole("button", { name: "Done" }))
    expect(await within(panel).findByText("Checkout team")).toBeInTheDocument()
    expect(must(calls("PATCH", patchPath)[0]).body).toEqual({
      tell_user_ids: [],
      tell_team_ids: [teamId],
    })
  })

  it("picks a model and an effort", async () => {
    const { user, calls, panel } = await open({
      "GET /models": fixture(componentSchemas.ModelCatalogue, {
        models: [
          fixture(componentSchemas.ModelEntry, {
            id: "anthropic/sonnet",
            label: "Sonnet 5.5",
            efforts: ["low", "medium"],
          }),
        ],
        default_model: "anthropic/sonnet",
      }),
      [patchRoute]: edited({
        model: "anthropic/sonnet",
        effort: "medium",
        changed: ["model"],
      }),
    })
    expect(within(panel).getByText("Server default")).toBeInTheDocument()
    await user.click(within(panel).getByRole("button", { name: "Edit model" }))
    await user.click(within(panel).getByRole("combobox", { name: "Model" }))
    await user.click(await screen.findByRole("option", { name: "Sonnet 5.5" }))
    await user.click(within(panel).getByRole("combobox", { name: "Effort" }))
    await user.click(await screen.findByRole("option", { name: "medium" }))
    await user.click(within(panel).getByRole("button", { name: "Done" }))
    expect(
      await within(panel).findByText("Sonnet 5.5 · Medium")
    ).toBeInTheDocument()
    expect(must(calls("PATCH", patchPath)[0]).body).toEqual({
      model: "anthropic/sonnet",
      effort: "medium",
    })
  })

  it("edits the budget and refuses a run budget above the month's", async () => {
    const { user, calls, panel } = await open({
      [patchRoute]: edited({
        cost_cap_usd: 2,
        monthly_cap_usd: 60,
        changed: ["budget"],
      }),
    })
    await user.click(within(panel).getByRole("button", { name: "Edit budget" }))
    const perRun = within(panel).getByRole("textbox", {
      name: "Budget per run",
    })
    await user.clear(perRun)
    await user.type(perRun, "90")
    await user.click(within(panel).getByRole("button", { name: "Done" }))
    expect(
      within(panel).getByText(
        "The budget per run cannot be more than the budget per month."
      )
    ).toBeInTheDocument()
    expect(calls("PATCH", patchPath)).toHaveLength(0)

    await user.clear(perRun)
    await user.type(perRun, "2")
    const perMonth = within(panel).getByRole("textbox", {
      name: "Budget per month",
    })
    await user.clear(perMonth)
    await user.type(perMonth, "60")
    await user.click(within(panel).getByRole("button", { name: "Done" }))
    expect(
      await within(panel).findByText("$2.00 a run, $60.00 a month")
    ).toBeInTheDocument()
    expect(must(calls("PATCH", patchPath)[0]).body).toEqual({
      cost_cap_usd: 2,
      monthly_cap_usd: 60,
    })
  })

  it("turns both amounts off when they are emptied", async () => {
    const { user, calls, panel } = await open({
      [patchRoute]: edited({
        cost_cap_usd: null,
        monthly_cap_usd: null,
        changed: ["budget"],
      }),
    })
    await user.click(within(panel).getByRole("button", { name: "Edit budget" }))
    for (const name of ["Budget per run", "Budget per month"]) {
      await user.clear(within(panel).getByRole("textbox", { name }))
    }
    await user.click(within(panel).getByRole("button", { name: "Done" }))
    expect(
      await within(panel).findByText("No limit per run, no limit per month")
    ).toBeInTheDocument()
    expect(must(calls("PATCH", patchPath)[0]).body).toEqual({
      cost_cap_usd: null,
      monthly_cap_usd: null,
    })
  })

  it("edits a trigger and backtests the edited one", async () => {
    const changedRule = { ...rule, rule: { ...rule.rule, threshold: 3 } }
    const { user, calls, panel } = await open({
      [patchRoute]: edited({ triggers: [changedRule], changed: ["triggers"] }),
    })
    await within(panel).findByText("3 wakes in 7 days · up to $4.50")
    await user.click(
      within(panel).getByRole("button", { name: "Edit trigger" })
    )
    const threshold = within(panel).getByRole("textbox", { name: "Threshold" })
    expect(threshold).toHaveValue("2")
    await user.clear(threshold)
    await user.type(threshold, "3")
    await user.click(within(panel).getByRole("button", { name: "Done" }))

    expect(
      await within(panel).findByText(
        "Error rate of checkout above 3% for 5 minutes"
      )
    ).toBeInTheDocument()
    expect(must(calls("PATCH", patchPath)[0]).body).toEqual({
      triggers: [changedRule],
    })
    await waitFor(() => {
      expect(
        calls("POST", "/custom-agents/backtest").map((c) => c.body)
      ).toMatchObject([{ trigger: rule }, { trigger: changedRule }])
    })
  })

  it("filters the activity of an event trigger and lists the chosen kinds first", async () => {
    const event = {
      kind: "event",
      event: { types: ["run.failed"] },
      cooldown_seconds: 300,
    } as const
    const { user, panel } = await open({
      ...drafting("/custom-agents/draft", answer(draft({ triggers: [event] }))),
    })
    await user.click(
      await within(panel).findByRole("button", { name: "Edit trigger" })
    )
    const kinds = within(panel).getByRole("group", { name: "Event types" })
    const lists = within(kinds).getAllByRole("list")
    expect(lists[0]).toHaveAccessibleName("Chosen")
    expect(
      within(must(lists[0])).getByRole("checkbox", { name: "Run failed" })
    ).toBeChecked()
    expect(lists[1]).toHaveAccessibleName("Dashboards")

    await user.type(
      within(panel).getByRole("searchbox", { name: "Filter activity" }),
      "annotation"
    )
    expect(
      within(kinds)
        .getAllByRole("list")
        .map((list) => list.getAttribute("aria-labelledby") ?? "")
        .map((id) => document.getElementById(id)?.textContent)
    ).toEqual(["Annotations"])
    const added = within(kinds).getByRole("checkbox", {
      name: "Annotation added",
    })
    await user.click(added)
    expect(added).toBeChecked()
    expect(within(kinds).getAllByRole("checkbox")).toHaveLength(3)

    await user.clear(
      within(panel).getByRole("searchbox", { name: "Filter activity" })
    )
    await user.type(
      within(panel).getByRole("searchbox", { name: "Filter activity" }),
      "no such thing"
    )
    expect(within(kinds).getByText("No activity matches.")).toBeInTheDocument()
  })

  it("limits an event trigger to the alerts of one alert rule", async () => {
    const event = { kind: "event", event: { types: ["alert.opened"] } } as const
    const ruleId = "0a1b2c3d-0000-4000-8000-0000000000f7"
    const { user, panel, calls } = await open({
      ...drafting("/custom-agents/draft", answer(draft({ triggers: [event] }))),
      [patchRoute]: problem(422, "scope_not_readable", "Not there"),
      "GET /alert-rules": fixture(componentSchemas.AlertRuleList, {
        alert_rules: [
          {
            id: ruleId,
            name: "Checkout errors",
            kind: "service_signal",
            source: { datasource_uid: "prom", signal: "error_rate" },
          },
        ],
      }),
    })
    await user.click(
      await within(panel).findByRole("button", { name: "Edit trigger" })
    )
    await user.click(within(panel).getByRole("combobox", { name: "Scope" }))
    await user.click(
      await screen.findByRole("option", { name: "One alert rule" })
    )
    await user.click(
      await within(panel).findByRole("combobox", { name: "Alert rule" })
    )
    await user.click(
      await screen.findByRole("option", { name: "Checkout errors" })
    )
    await user.click(within(panel).getByRole("button", { name: "Done" }))
    await waitFor(() => {
      expect(calls("PATCH", patchPath)).toHaveLength(1)
    })
    expect(must(calls("PATCH", patchPath)[0]).body).toMatchObject({
      triggers: [{ event: { types: ["alert.opened"], alert_rule_id: ruleId } }],
    })
  })

  it("keeps the editor open with the server's reason when an edit is refused", async () => {
    const { user, panel } = await open({
      [patchRoute]: problem(422, "tool_not_allowed", "Not allowed"),
    })
    await user.click(within(panel).getByRole("button", { name: "Edit tools" }))
    await user.click(
      within(panel).getByRole("button", { name: "Remove query_range" })
    )
    await user.click(within(panel).getByRole("button", { name: "Done" }))
    expect(
      await within(panel).findByText(
        "The owner may not give this agent one of these tools."
      )
    ).toBeInTheDocument()
    expect(within(panel).getByRole("button", { name: "Done" })).toBeEnabled()
  })

  it("freezes the composer and every edit control while an edit is in flight", async () => {
    let release: (answer: Response) => void = () => undefined
    const held = new Promise<Response>((resolve) => {
      release = resolve
    })
    const { user, panel } = await open({ [patchRoute]: () => held })
    await user.click(
      within(panel).getByRole("button", { name: "Edit instructions" })
    )
    const field = within(panel).getByRole("textbox", {
      name: "What to watch and when to report",
    })
    await user.clear(field)
    await user.type(field, "Edited.")
    await user.click(within(panel).getByRole("button", { name: "Done" }))

    await waitFor(() => {
      expect(screen.getByLabelText("Ask for a change")).toHaveAttribute(
        "readonly"
      )
    })
    expect(
      within(panel).getByRole("button", { name: "Edit budget" })
    ).toBeDisabled()
    expect(
      within(panel).getByRole("button", { name: "Edit trigger" })
    ).toBeDisabled()
    expect(
      within(panel).getByRole("button", { name: "Backtest" })
    ).toBeDisabled()

    release(edited({ instructions: "Edited.", changed: ["instructions"] }))
    await within(panel).findByText("Draft 2 · edited by you · not saved")
    expect(screen.getByLabelText("Ask for a change")).not.toHaveAttribute(
      "readonly"
    )
    expect(
      within(panel).getByRole("button", { name: "Edit budget" })
    ).toBeEnabled()
  })

  it("freezes the edit controls while Observer is drafting", async () => {
    let release: (answer: Response) => void = () => undefined
    const held = new Promise<Response>((resolve) => {
      release = resolve
    })
    const replies = [answer(draft()), held]
    const made = app("/agents/new", {
      ...drafting("/custom-agents/draft", () => replies.shift()),
    })
    await describeIt(made.user, "Watch checkout")
    const panel = await draftPanel("Checkout watcher")
    await made.user.type(
      screen.getByLabelText("Ask for a change"),
      "Spend less"
    )
    await made.user.click(
      screen.getByRole("button", { name: "Ask for the change" })
    )
    await waitFor(() => {
      expect(
        within(panel).getByRole("button", { name: "Edit budget" })
      ).toBeDisabled()
    })
    release(answer(draft({ number: 2, changed: ["budget"] })))
    await within(panel).findByText("Draft 2 · not saved")
    expect(
      within(panel).getByRole("button", { name: "Edit budget" })
    ).toBeEnabled()
  })

  it("saves the edited draft by its run", async () => {
    const { user, calls, panel } = await open({
      [patchRoute]: edited({
        instructions: "Edited.",
        changed: ["instructions"],
      }),
      "POST /custom-agents": customAgent,
      [`GET /custom-agents/${agentId}`]: customAgent,
    })
    await user.click(
      within(panel).getByRole("button", { name: "Edit instructions" })
    )
    const field = within(panel).getByRole("textbox", {
      name: "What to watch and when to report",
    })
    await user.clear(field)
    await user.type(field, "Edited.")
    await user.click(within(panel).getByRole("button", { name: "Done" }))
    await within(panel).findByText("Draft 2 · edited by you · not saved")
    await user.click(within(panel).getByRole("button", { name: "Save agent" }))
    await waitFor(() => {
      expect(calls("POST", "/custom-agents")).toHaveLength(1)
    })
    expect(must(calls("POST", "/custom-agents")[0]).body).toEqual({
      draft_run_id: runId,
    })
  })
})

describe("The Manual form", () => {
  it("is gone from the new agent page", async () => {
    app("/agents/new")
    await screen.findByLabelText("Describe the agent")
    expect(screen.queryByText("Manual")).toBeNull()
    expect(screen.queryByRole("tab")).toBeNull()
    expect(screen.queryByLabelText("Name")).toBeNull()
  })
})

describe("The new agent page layout", () => {
  afterEach(() => {
    vi.restoreAllMocks()
  })

  function screenWidth(width: number) {
    const real = window.matchMedia.bind(window)
    vi.spyOn(window, "matchMedia").mockImplementation((query) => {
      const max = /max-width:\s*(\d+)px/.exec(query)
      return Object.defineProperty(real(query), "matches", {
        value: max === null ? false : width <= Number(max[1]),
      })
    })
  }

  it("holds the draft panel in the page itself, beside the chat", async () => {
    app("/agents/new")
    const panel = await draftPanel("New agent")
    expect(panel.closest("main")).not.toBeNull()
    expect(
      within(panel).getByRole("separator", { name: /Resize/ })
    ).toBeInTheDocument()
  })

  it("stacks the draft card under the chat on a phone, with its rows not set before the first draft", async () => {
    screenWidth(500)
    app("/agents/new")
    const card = await screen.findByRole("region", { name: "New agent" })
    expect(within(card).getAllByText("Not set")).toHaveLength(6)
    expect(
      within(card).getByRole("button", { name: "Save agent" })
    ).toBeDisabled()
    expect(
      screen.queryByRole("complementary", { name: "New agent" })
    ).toBeNull()
  })
})

describe("Describe on the Studio home", () => {
  function listedOf(kinds: readonly ("builtin" | "custom")[]) {
    return {
      agents: kinds.map((kind) =>
        fixture(componentSchemas.AgentListItem, {
          id: kind === "builtin" ? "observer" : agentId,
          kind,
          name: kind === "builtin" ? "Observer" : "Checkout watcher",
          state: "active",
        })
      ),
      total_count: kinds.length,
    }
  }

  it("drafts on the new agent page from the empty Studio", async () => {
    const { user, calls, router } = app("/agents", {
      "GET /agents": listedOf(["builtin"]),
      ...drafting("/custom-agents/draft", answer(draft())),
    })
    await describeIt(user, "Watch checkout")
    await waitFor(() => {
      expect(router.state.location.pathname).toBe("/agents/new")
    })
    expect(await draftPanel("Checkout watcher")).toBeInTheDocument()
    expect(calls("POST", "/custom-agents/draft")).toHaveLength(1)
    expect(calls("POST", "/custom-agents")).toHaveLength(0)
  })

  it("keeps the handed request when its draft fails", async () => {
    const { user, router } = app("/agents", {
      "GET /agents": listedOf(["builtin"]),
      ...drafting("/custom-agents/draft", problem(500, "internal", "Down")),
    })
    await describeIt(user, "Watch checkout")
    await waitFor(() => {
      expect(router.state.location.pathname).toBe("/agents/new")
    })
    await waitFor(() => {
      expect(screen.getByLabelText("Describe the agent")).toHaveValue(
        "Watch checkout"
      )
    })
    expect(screen.getByRole("alert")).toBeInTheDocument()
  })

  it("asks for a request before leaving the empty Studio", async () => {
    const { user, calls, router } = app("/agents", {
      "GET /agents": listedOf(["builtin"]),
    })
    await user.click(
      await screen.findByRole("button", { name: "Draft the agent" })
    )
    expect(
      await screen.findByText("Say what the agent should watch first.")
    ).toBeInTheDocument()
    expect(router.state.location.pathname).toBe("/agents")
    expect(calls("POST", "/custom-agents/draft")).toHaveLength(0)
  })

  it("shows no composer once an agent is saved", async () => {
    app("/agents", {
      "GET /agents": listedOf(["builtin", "custom"]),
      "GET /custom-agents": {
        custom_agents: [customAgent],
        next_cursor: null,
        total_count: 1,
      },
    })
    await screen.findByRole("grid", { name: "Agents" })
    expect(screen.queryByLabelText("Describe the agent")).toBeNull()
  })

  it("shows a Viewer no composer", async () => {
    app("/agents", { "GET /agents": listedOf(["builtin"]) }, asRole("viewer"))
    await screen.findByRole("grid", { name: "Agents" })
    expect(screen.queryByLabelText("Describe the agent")).toBeNull()
  })
})

it("shows the request for an agent with its Markdown formatted", () => {
  render(<Request text="Check **cart** every night" />)
  expect(screen.getByText("cart").tagName).toBe("STRONG")
})
