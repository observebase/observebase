import { act, screen, waitFor, within } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { agentKeys } from "@/api/keys"
import { everythingOffered } from "@/api/me"
import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture, type Partially } from "@/test/api-fixtures"
import { emitActivity } from "@/test/emit-activity"
import { must } from "@/test/must"
import { pageOf } from "@/test/paged"
import { ada, asRole, problem, renderApp, type Routes } from "@/test/web-app"

import type { AgentListItem } from "./queries"

const grantId = "0a1b2c3d-0000-4000-8000-0000000000a1"
const accountId = "0a1b2c3d-0000-4000-8000-0000000000b1"
const savedId = "0a1b2c3d-0000-4000-8000-0000000000c1"
const a2aId = "0a1b2c3d-0000-4000-8000-0000000000c2"

const stats = {
  runs: 4,
  failed: 1,
  cost_usd: 0.5,
  unpriced_runs: 0,
  median_queue_wait_seconds: 30,
}

const observerAgent = {
  enabled: true,
  provider: "anthropic",
  model: "claude-opus",
  scope: "workspace" as const,
  last_7_days: stats,
}

function row(patch: Partially<AgentListItem>): AgentListItem {
  return fixture(componentSchemas.AgentListItem, patch)
}

const owner = { kind: "user" as const, id: ada.id, name: "Ada Lovelace" }

const rows = [
  row({
    id: "observer",
    kind: "builtin",
    name: "Observer",
    state: "active",
    last_run: {
      id: "r1",
      state: "succeeded",
      result_kind: "answer",
      investigation: false,
      created_at: "2026-12-10T10:00:00Z",
    },
    month_cost_usd: 0.5,
  }),
  row({
    id: savedId,
    kind: "custom",
    name: "Checkout watcher",
    state: "active",
    owner,
    triggers: [
      {
        kind: "schedule",
        event: null,
        rule: null,
        schedule: { interval_seconds: 3600 },
      },
    ],
    trigger_count: 3,
    monthly_cap_usd: 40,
    month_cost_usd: 12.4,
    last_run: {
      id: "r2",
      state: "running",
      result_kind: "none",
      investigation: true,
      created_at: "2026-12-10T10:00:00Z",
    },
  }),
  row({
    id: grantId,
    kind: "mcp",
    name: "Claude Code",
    state: "active",
    owner,
    grant_id: grantId,
    connected_at: "2026-12-02T10:00:00Z",
    presence: "listening",
  }),
  row({
    id: accountId,
    kind: "service_account",
    name: "ci-bot",
    state: "active",
    owner,
    service_account_id: accountId,
    role: "editor",
  }),
  row({
    id: a2aId,
    kind: "a2a",
    name: "Triage bot",
    state: "unreachable",
    owner,
    endpoint_host: "agents.example.com",
    write_mode: "propose",
  }),
]

const overview = fixture(componentSchemas.AgentsOverview, {
  agents: rows,
  total_count: rows.length,
  observebase_agent: observerAgent,
})

const customAgents = pageOf("custom_agents", [
  fixture(componentSchemas.CustomAgent, {
    id: savedId,
    name: "Checkout watcher",
    owner,
    state: "active",
    allowed_actions: ["update", "pause", "run", "delete"],
  }),
  fixture(componentSchemas.CustomAgent, {
    id: a2aId,
    name: "Triage bot",
    owner,
    state: "unreachable",
    allowed_actions: ["update", "delete"],
  }),
])

const connectedList = fixture(componentSchemas.AgentConnectedList, {
  connected: [
    {
      grant_id: grantId,
      client_name: "Claude Code",
      mode: "direct",
      presence: "listening",
      writes_7d: 7,
      last_7_days: stats,
    },
  ],
  total_count: 1,
})

const accountsList = fixture(componentSchemas.AgentServiceAccountList, {
  service_accounts: [
    {
      id: accountId,
      name: "ci-bot",
      presence: "offline",
      last_seen_at: null,
      last_7_days: stats,
    },
  ],
  total_count: 1,
})

function run(id: string, title: string, openable = true) {
  return fixture(componentSchemas.AgentRun, {
    id,
    title,
    state: "succeeded",
    openable,
    cost_usd: 0.25,
    requested_by: { kind: "user", name: "Grace Hopper" },
    dashboard: { id: "d1", title: "Checkout" },
    observation: { id: "o1", title: "Slow carts" },
  })
}

function moved(changed: number) {
  return Response.json(
    fixture(componentSchemas.CustomAgentsMoved, { changed }),
    { status: 200 }
  )
}

function agentsApp(
  url = "/agents",
  routes: Routes = {},
  role = asRole("admin")
) {
  return renderApp(url, {
    principal: role,
    routes: {
      "GET /agents": overview,
      "GET /custom-agents": customAgents,
      "GET /agents/connected": connectedList,
      "GET /agents/service-accounts": accountsList,
      "GET /instance": fixture(componentSchemas.Instance, {
        mcp_url: "https://observebase.example.com/mcp",
      }),
      ...routes,
    },
  })
}

function listed(agents: AgentListItem[], total = agents.length) {
  return { ...overview, agents, total_count: total }
}

function cellOf(grid: HTMLElement, name: string) {
  return must(
    within(grid)
      .getByText(name, { selector: "a, span" })
      .closest<HTMLElement>("[role=row]") ?? undefined
  )
}

function dotOf(row: HTMLElement, state: string) {
  const label = within(row).getByText(state)
  return label.previousElementSibling?.getAttribute("data-status")
}

afterEach(() => {
  vi.useRealTimers()
  vi.unstubAllGlobals()
})

describe("Agent Studio list", () => {
  it("titles each card with the agent's mark and name on a phone", async () => {
    const real = window.matchMedia.bind(window)
    const media = vi.spyOn(window, "matchMedia").mockImplementation((query) =>
      Object.defineProperty(real(query), "matches", {
        value: query.includes("max-width"),
      })
    )
    agentsApp()
    const grid = await screen.findByRole("grid", { name: "Agents" })
    const observer = await within(grid).findByRole("link", { name: "Observer" })
    const card = must(
      observer.closest<HTMLElement>("[data-narrow-row]") ?? undefined
    )
    const title = must(card.firstElementChild ?? undefined)
    expect(title).toContainElement(observer)
    expect(title).not.toHaveAttribute("data-label")
    expect(card.querySelector('[data-label=""]')).toBeNull()
    media.mockRestore()
  })

  it("lists every agent with its kind, owner, state, last run and month", async () => {
    const { user, calls, router } = agentsApp("/agents", {
      [`POST /custom-agents/${savedId}/run`]: Response.json(
        {
          run_id: "r9",
          state: "queued",
          chat_id: "c9",
          thread_id: "t9",
        },
        { status: 202 }
      ),
    })
    const grid = await screen.findByRole("grid", { name: "Agents" })
    expect(
      within(grid).getByRole("link", { name: "Observer" })
    ).toHaveAttribute("href", "/agents/observer")
    expect(
      within(grid).getByRole("link", { name: "Checkout watcher" })
    ).toHaveAttribute("href", `/agents/custom/${savedId}`)
    expect(
      within(grid).getByRole("link", { name: "Claude Code" })
    ).toHaveAttribute("href", `/agents/mcp-${grantId}`)
    expect(within(grid).getByRole("link", { name: "ci-bot" })).toHaveAttribute(
      "href",
      `/agents/sa-${accountId}`
    )
    expect(
      within(grid).getByRole("link", { name: "Triage bot" })
    ).toHaveAttribute("href", `/agents/custom/${a2aId}`)

    const observer = cellOf(grid, "Observer")
    expect(within(observer).getByText("Built in")).toBeInTheDocument()
    expect(within(observer).getByText("Observebase")).toBeInTheDocument()
    expect(
      within(observer).getByText("Answers chats, comments and mentions")
    ).toBeInTheDocument()
    expect(within(observer).getByText("Finished")).toBeInTheDocument()
    expect(within(observer).getByText("No cap")).toBeInTheDocument()

    const watcher = cellOf(grid, "Checkout watcher")
    expect(within(watcher).getByText("Every hour")).toBeInTheDocument()
    expect(within(watcher).getByText("+2 more")).toBeInTheDocument()
    expect(within(watcher).getByText("Running")).toBeInTheDocument()
    expect(within(watcher).getByText("Investigating")).toBeInTheDocument()
    expect(within(watcher).getByText("$12.40")).toBeInTheDocument()
    expect(within(watcher).getByText("of $40")).toBeInTheDocument()
    expect(within(watcher).getByText("Ada Lovelace")).toBeInTheDocument()
    expect(dotOf(watcher, "Running")).toBe("running")
    expect(dotOf(observer, "Active")).toBe("ok")

    expect(
      within(cellOf(grid, "Claude Code")).getByText("Connected 2 Dec")
    ).toBeInTheDocument()
    expect(
      within(cellOf(grid, "ci-bot")).getByText("Takes runs, role Editor")
    ).toBeInTheDocument()
    expect(
      within(cellOf(grid, "ci-bot")).getByText("Ada Lovelace")
    ).toBeInTheDocument()
    const triage = cellOf(grid, "Triage bot")
    expect(
      within(triage).getByText("agents.example.com · proposes")
    ).toBeInTheDocument()
    expect(within(triage).getByText("Unreachable")).toBeInTheDocument()
    expect(dotOf(triage, "Unreachable")).toBe("warning")

    expect(
      within(grid).getAllByRole("button", { name: /Run .* now/ })
    ).toHaveLength(1)
    expect(document.title).toBe("Agent Studio - Observebase")
    await user.click(
      within(grid).getByRole("button", { name: "Run Checkout watcher now" })
    )
    await waitFor(() => {
      expect(calls("POST", `/custom-agents/${savedId}/run`)).toHaveLength(1)
    })
    await waitFor(() => {
      expect(router.state.location.pathname).toBe(`/agents/custom/${savedId}`)
      expect(router.state.location.search).toEqual({ message: "t9" })
    })
  })

  it("fills a spent budget's bar in the warning color", async () => {
    agentsApp("/agents", {
      "GET /agents": listed([
        row({
          id: savedId,
          kind: "custom",
          name: "Nightly cart health",
          state: "paused_budget",
          owner,
          monthly_cap_usd: 15,
          month_cost_usd: 15,
        }),
        row({
          id: a2aId,
          kind: "custom",
          name: "Payment latency",
          state: "active",
          owner,
          monthly_cap_usd: 25,
          month_cost_usd: 6.1,
        }),
      ]),
    })
    const grid = await screen.findByRole("grid", { name: "Agents" })
    const spent = cellOf(grid, "Nightly cart health")
    expect(within(spent).getByText("$15.00")).toBeInTheDocument()
    expect(within(spent).getByText("of $15")).toBeInTheDocument()
    expect(spent.querySelector(".block.bg-status-warning")).not.toBeNull()
    const under = cellOf(grid, "Payment latency")
    expect(within(under).getByText("$6.10")).toBeInTheDocument()
    expect(under.querySelector(".block.bg-primary")).not.toBeNull()
    expect(under.querySelector(".block.bg-status-warning")).toBeNull()
  })

  it("searches and filters the list through the address", async () => {
    const { user, router, calls } = agentsApp("/agents", {
      "GET /agents": (request: { search: URLSearchParams }) =>
        request.search.get("kind") === "a2a" ? listed([]) : overview,
    })
    await screen.findByRole("grid", { name: "Agents" })
    await user.type(
      screen.getByRole("searchbox", { name: "Search agents" }),
      "watch"
    )
    await waitFor(() => {
      expect(calls("GET", "/agents").at(-1)?.search.get("q")).toBe("watch")
    })
    await user.click(screen.getByRole("combobox", { name: "Owner" }))
    await user.click(await screen.findByRole("option", { name: "Owner: you" }))
    await waitFor(() => {
      expect(calls("GET", "/agents").at(-1)?.search.get("owner")).toBe(ada.id)
    })
    await user.click(screen.getByRole("combobox", { name: "Kind" }))
    await user.click(await screen.findByRole("option", { name: "Kind: A2A" }))
    expect(
      await screen.findByText("No agents match these filters.")
    ).toBeInTheDocument()
    expect(router.state.location.search).toMatchObject({
      q: "watch",
      owner: "me",
      kind: "a2a",
    })
    await user.click(
      must(screen.getAllByRole("button", { name: "Clear filters" })[0])
    )
    await waitFor(() => {
      expect(router.state.location.search).toEqual({})
    })
    expect(
      await screen.findByRole("grid", { name: "Agents" })
    ).toBeInTheDocument()
  })

  it("reads the filters from the address", async () => {
    const { calls } = agentsApp("/agents?state=unreachable&q=%20triage%20")
    await screen.findByRole("grid", { name: "Agents" })
    const sent = must(calls("GET", "/agents")[0]).search
    expect(sent.get("state")).toBe("unreachable")
    expect(sent.get("q")).toBe("triage")
    expect(screen.getByRole("combobox", { name: "State" })).toHaveTextContent(
      "State: Unreachable"
    )
  })

  it("pages the agents through the address and the pager", async () => {
    const { user, router, calls } = agentsApp("/agents", {
      "GET /agents": (request: { search: URLSearchParams }) =>
        listed(
          [
            row({
              id: "a",
              kind: "custom",
              name:
                request.search.get("offset") === "0"
                  ? "First agent"
                  : "Next agent",
            }),
          ],
          120
        ),
    })
    expect(await screen.findByText("First agent")).toBeInTheDocument()
    expect(screen.getByText(/1-50 of 120 agents/)).toBeInTheDocument()
    expect(calls("GET", "/agents")[0]?.search.get("limit")).toBe("50")
    await user.click(screen.getByRole("link", { name: "Page 2" }))
    expect(await screen.findByText("Next agent")).toBeInTheDocument()
    expect(router.state.location.search).toMatchObject({ page: "2" })
    expect(screen.getByText(/51-100 of 120 agents/)).toBeInTheDocument()
  })

  it("offers each row's actions in its menu", async () => {
    const { user, calls } = agentsApp("/agents", {
      [`POST /custom-agents/${savedId}/pause`]: customAgents.custom_agents[0],
    })
    const grid = await screen.findByRole("grid", { name: "Agents" })
    await user.click(
      within(grid).getByRole("button", { name: "More for Checkout watcher" })
    )
    const menu = await screen.findByRole("menu")
    expect(
      within(menu)
        .getAllByRole("menuitem")
        .map((item) => item.textContent)
    ).toEqual(["Open", "Pause", "Delete agent"])
    await user.click(within(menu).getByRole("menuitem", { name: "Pause" }))
    await waitFor(() => {
      expect(calls("POST", `/custom-agents/${savedId}/pause`)).toHaveLength(1)
    })
    await user.click(
      within(grid).getByRole("button", { name: "More for Claude Code" })
    )
    expect(
      await screen.findByRole("menuitem", { name: "Manage in Preferences" })
    ).toHaveAttribute("href", "/preferences#connected-agents")
    await user.keyboard("{Escape}")
    await user.click(
      within(grid).getByRole("button", { name: "More for ci-bot" })
    )
    expect(
      await screen.findByRole("menuitem", { name: "API keys" })
    ).toHaveAttribute("href", "/keys")
  })

  it("deletes a custom agent from its row after a confirmation and stays on the list", async () => {
    const { user, calls, router } = agentsApp("/agents?kind=custom", {
      [`DELETE /custom-agents/${savedId}`]: null,
    })
    const grid = await screen.findByRole("grid", { name: "Agents" })
    await user.click(
      within(grid).getByRole("button", { name: "More for Checkout watcher" })
    )
    await user.click(
      await screen.findByRole("menuitem", { name: "Delete agent" })
    )
    const dialog = await screen.findByRole("alertdialog")
    expect(dialog).toHaveTextContent(
      "The agent stops and leaves the list. Its runs, cost and audit events are kept, and its chat threads and replies stay, read only and marked deleted."
    )
    await user.click(
      within(dialog).getByRole("button", { name: "Delete agent" })
    )
    await waitFor(() => {
      expect(calls("DELETE", `/custom-agents/${savedId}`)).toHaveLength(1)
      expect(screen.queryByRole("alertdialog")).toBeNull()
    })
    expect(router.state.location.pathname).toBe("/agents")
    expect(router.state.location.search).toMatchObject({ kind: "custom" })
  })

  it("offers no Delete agent when the server does not allow it", async () => {
    const { user } = agentsApp("/agents", {
      "GET /custom-agents": pageOf("custom_agents", [
        fixture(componentSchemas.CustomAgent, {
          id: savedId,
          name: "Checkout watcher",
          owner,
          state: "active",
          allowed_actions: ["run"],
        }),
      ]),
    })
    const grid = await screen.findByRole("grid", { name: "Agents" })
    await user.click(
      within(grid).getByRole("button", { name: "More for Checkout watcher" })
    )
    const menu = await screen.findByRole("menu")
    expect(
      within(menu).queryByRole("menuitem", { name: "Delete agent" })
    ).toBeNull()
  })

  it("asks an Admin before Pause all and offers an Editor none", async () => {
    const admin = agentsApp("/agents", {
      "POST /custom-agents/pause-all": () => moved(1),
    })
    await screen.findByRole("grid", { name: "Agents" })
    await admin.user.click(screen.getByRole("button", { name: "Pause all" }))
    const asked = await screen.findByRole("alertdialog", {
      name: "Pause 1 custom agent?",
    })
    await admin.user.click(
      within(asked).getByRole("button", { name: "Cancel" })
    )
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull())
    expect(admin.calls("POST", "/custom-agents/pause-all")).toHaveLength(0)
    await admin.user.click(screen.getByRole("button", { name: "Pause all" }))
    await admin.user.click(
      within(await screen.findByRole("alertdialog")).getByRole("button", {
        name: "Pause all",
      })
    )
    await waitFor(() => {
      expect(admin.calls("POST", "/custom-agents/pause-all")).toHaveLength(1)
      expect(screen.queryByRole("alertdialog")).toBeNull()
    })
    admin.unmount()
    agentsApp("/agents", {}, asRole("editor"))
    await screen.findByRole("grid", { name: "Agents" })
    expect(screen.queryByRole("button", { name: "Pause all" })).toBeNull()
    expect(
      within(screen.getByRole("grid", { name: "Agents" })).queryByRole(
        "button",
        { name: "More for ci-bot" }
      )
    ).toBeInTheDocument()
  })

  it("tells everyone when an Admin paused the agents and lets only an Admin resume them, after asking", async () => {
    const held = pageOf("custom_agents", [
      fixture(componentSchemas.CustomAgent, {
        id: savedId,
        name: "Checkout watcher",
        state: "paused_admin",
        state_changed_at: "2026-12-04T10:00:00Z",
        allowed_actions: ["update", "delete"],
      }),
    ])
    const admin = agentsApp("/agents", {
      "GET /custom-agents": held,
      "POST /custom-agents/resume-all": () => moved(1),
    })
    expect(
      await screen.findByText(/An Admin paused 1 custom agent/)
    ).toBeInTheDocument()
    expect(screen.queryByRole("button", { name: "Pause all" })).toBeNull()
    await admin.user.click(screen.getByRole("button", { name: "Resume all" }))
    const asked = await screen.findByRole("alertdialog", {
      name: "Resume 1 custom agent?",
    })
    expect(admin.calls("POST", "/custom-agents/resume-all")).toHaveLength(0)
    await admin.user.click(
      within(asked).getByRole("button", { name: "Resume all" })
    )
    await waitFor(() => {
      expect(admin.calls("POST", "/custom-agents/resume-all")).toHaveLength(1)
      expect(screen.queryByRole("alertdialog")).toBeNull()
    })
    admin.unmount()
    agentsApp("/agents", { "GET /custom-agents": held }, asRole("editor"))
    await screen.findByText(/An Admin paused 1 custom agent/)
    expect(screen.queryByRole("button", { name: "Resume all" })).toBeNull()
  })

  it("shows an Editor the empty Studio while only Observer is listed", async () => {
    const { user, calls, router } = agentsApp(
      "/agents",
      {
        "GET /agents": listed([must(rows[0])]),
        "GET /agent": fixture(componentSchemas.AgentInfo, { available: true }),
      },
      asRole("editor")
    )
    expect(
      await screen.findByText("What should your first agent watch?")
    ).toBeInTheDocument()
    expect(screen.queryByRole("grid", { name: "Agents" })).toBeNull()
    expect(screen.queryByRole("link", { name: "New agent" })).toBeNull()
    expect(screen.getByRole("link", { name: "Observer" })).toHaveAttribute(
      "href",
      "/agents/observer"
    )
    await user.click(
      screen.getByRole("button", {
        name: "Check cart health every night at 02:00",
      })
    )
    const field = await screen.findByLabelText("Describe the agent")
    expect(field).toHaveValue("Check cart health every night at 02:00")
    expect(field).toHaveFocus()
    await user.click(screen.getByRole("button", { name: "Draft the agent" }))
    await waitFor(() => {
      expect(router.state.location.pathname).toBe("/agents/new")
    })
    await waitFor(() => {
      expect(calls("POST", "/custom-agents/draft")).toHaveLength(1)
    })
    expect(calls("POST", "/custom-agents/draft")[0]?.body).toMatchObject({
      request: "Check cart health every night at 02:00",
    })
  })

  it("keeps the list for a Viewer, a filter and a second page", async () => {
    const viewer = agentsApp(
      "/agents",
      { "GET /agents": listed([must(rows[0])]) },
      asRole("viewer")
    )
    await screen.findByRole("grid", { name: "Agents" })
    expect(screen.queryByText("What should your first agent watch?")).toBeNull()
    expect(screen.queryByRole("link", { name: "New agent" })).toBeNull()
    viewer.unmount()
    agentsApp(
      "/agents?kind=builtin",
      { "GET /agents": listed([must(rows[0])]) },
      asRole("editor")
    )
    await screen.findByRole("grid", { name: "Agents" })
    expect(screen.getByRole("link", { name: "New agent" })).toHaveAttribute(
      "href",
      "/agents/new"
    )
  })

  it("keeps the list on a second page", async () => {
    agentsApp(
      "/agents?page=2",
      { "GET /agents": listed([must(rows[0])], 51) },
      asRole("editor")
    )
    await screen.findByRole("grid", { name: "Agents" })
    expect(screen.queryByText("What should your first agent watch?")).toBeNull()
  })

  it("keeps a held agent's state while a run of it is still going", async () => {
    agentsApp("/agents", {
      "GET /agents": listed([
        row({
          id: savedId,
          kind: "custom",
          name: "Checkout watcher",
          state: "paused_budget",
          last_run: {
            id: "r2",
            state: "running",
            result_kind: "none",
            investigation: false,
            created_at: "2026-12-10T10:00:00Z",
          },
        }),
      ]),
    })
    const grid = await screen.findByRole("grid", { name: "Agents" })
    const watcher = cellOf(grid, "Checkout watcher")
    expect(
      within(watcher).getByText("Paused: budget spent")
    ).toBeInTheDocument()
    expect(within(watcher).getAllByText("Running")).toHaveLength(1)
  })

  it("says when there are no agents", async () => {
    agentsApp("/agents", { "GET /agents": listed([]) }, asRole("viewer"))
    expect(await screen.findByText("No agents")).toBeInTheDocument()
    expect(
      screen.getByText("Only Editors and Admins can create an agent.")
    ).toBeInTheDocument()
  })

  it("tells a service account the page is for users", async () => {
    agentsApp("/agents", {
      "GET /agents": problem(403, "user_session_required", "Users only"),
    })
    expect(
      await screen.findByText("The Agents page is for signed-in users.")
    ).toBeInTheDocument()
  })

  it("offers a retry when the agents cannot be loaded", async () => {
    agentsApp("/agents", {
      "GET /agents": problem(500, "internal", "Down"),
    })
    expect(
      await screen.findByText("Could not load the agents")
    ).toBeInTheDocument()
  })

  it("opens the connect panel with the client command and closes it", async () => {
    const { user, router } = agentsApp("/agents")
    await user.click(
      await screen.findByRole("button", { name: "Connect an agent" })
    )
    const panel = await screen.findByRole("complementary", {
      name: "Connect an agent",
    })
    expect(router.state.location.search).toEqual({ connect: "1" })
    expect(
      await within(panel).findByText(
        "claude mcp add --transport http observebase https://observebase.example.com/mcp"
      )
    ).toBeInTheDocument()
    expect(
      within(panel).getByText("Waiting for Claude Code to connect")
    ).toBeInTheDocument()
    await user.click(within(panel).getByRole("button", { name: /Close/ }))
    await waitFor(() => {
      expect(router.state.location.search).toEqual({})
    })
  })

  it("says when the server address cannot be loaded", async () => {
    agentsApp("/agents?connect=1", {
      "GET /instance": problem(500, "internal", "Down"),
    })
    expect(
      await screen.findByText("Could not load the server address")
    ).toBeInTheDocument()
  })

  it("refreshes the list when the connect panel sees a new connection", async () => {
    let connected = connectedList.connected
    let agents = rows
    agentsApp("/agents?connect=1", {
      "GET /agents": () => listed(agents),
      "GET /agents/connected": () => ({
        ...connectedList,
        connected,
        total_count: connected.length,
      }),
    })
    const panel = await screen.findByRole("complementary", {
      name: "Connect an agent",
    })
    await within(panel).findByText("Waiting for Claude Code to connect")
    const grid = await screen.findByRole("grid", { name: "Agents" })
    expect(within(grid).queryByText("Cursor")).not.toBeInTheDocument()
    connected = [
      ...connectedList.connected,
      {
        ...must(connectedList.connected[0]),
        grant_id: "g2",
        client_name: "Cursor",
      },
    ]
    agents = [...rows, row({ id: "g2", kind: "mcp", name: "Cursor" })]
    emitActivity("mcp_client.connected")
    expect(
      await within(panel).findByText("Connected: Cursor")
    ).toBeInTheDocument()
    expect(await within(grid).findByText("Cursor")).toBeInTheDocument()
  })

  it.each([
    ["editor", 10_000, 1],
    ["admin", 10_000, 0],
    ["admin", 120_000, 1],
  ] as const)(
    "reads the connections of an %s who waits, in %i ms: %i times",
    async (role, waited, times) => {
      vi.useFakeTimers({ shouldAdvanceTime: true })
      const { calls } = agentsApp("/agents?connect=1", {}, asRole(role))
      await screen.findByText("Waiting for Claude Code to connect")
      await act(() => vi.advanceTimersByTimeAsync(2_000))
      const before = calls("GET", "/agents/connected").length
      await act(() => vi.advanceTimersByTimeAsync(waited - 1_000))
      expect(calls("GET", "/agents/connected")).toHaveLength(before + times)
    }
  )

  it("names a client as soon as it connects and keeps the filters when done", async () => {
    let connected = connectedList.connected
    const { user, router, queryClient } = agentsApp(
      "/agents?kind=mcp&connect=1",
      { "GET /agents/connected": () => ({ ...connectedList, connected }) }
    )
    const panel = await screen.findByRole("complementary", {
      name: "Connect an agent",
    })
    await within(panel).findByText("Waiting for Claude Code to connect")
    connected = [
      ...connectedList.connected,
      {
        ...must(connectedList.connected[0]),
        grant_id: "g2",
        client_name: "Cursor",
      },
    ]
    await act(() => queryClient.invalidateQueries({ queryKey: agentKeys.all }))
    expect(
      await within(panel).findByText("Connected: Cursor")
    ).toBeInTheDocument()
    await user.click(within(panel).getByRole("button", { name: "Done" }))
    await waitFor(() => {
      expect(router.state.location.search).toEqual({ kind: "mcp" })
    })
  })
})

describe("Agent Studio with the built-in agent off", () => {
  const off = {
    "GET /me": fixture(componentSchemas.Me, {
      ...asRole("admin"),
      builtin_agent: false,
      studio: false,
    }),
  }

  it("lists the agents but links no custom agent and offers no New agent or Run now", async () => {
    agentsApp("/agents", {
      ...off,
      "GET /custom-agents": pageOf("custom_agents", [
        fixture(componentSchemas.CustomAgent, {
          id: savedId,
          name: "Checkout watcher",
          state: "paused_admin",
          allowed_actions: ["update", "delete"],
        }),
      ]),
    })
    const grid = await screen.findByRole("grid", { name: "Agents" })
    expect(
      within(grid).getByRole("link", { name: "Claude Code" })
    ).toBeInTheDocument()
    expect(within(grid).getByText("Checkout watcher")).toBeInTheDocument()
    expect(
      within(grid).queryByRole("link", { name: "Checkout watcher" })
    ).not.toBeInTheDocument()
    expect(
      within(grid).queryByRole("button", { name: /Run .* now/ })
    ).not.toBeInTheDocument()
    expect(
      screen.queryByRole("link", { name: "New agent" })
    ).not.toBeInTheDocument()
    expect(screen.queryByRole("button", { name: "Pause all" })).toBeNull()
    expect(screen.queryByText(/paused by an Admin/)).toBeNull()
    expect(screen.queryByRole("button", { name: "Resume all" })).toBeNull()
  })

  it("keeps the list while only Observer is listed", async () => {
    agentsApp("/agents", { ...off, "GET /agents": listed([must(rows[0])]) })
    await screen.findByRole("grid", { name: "Agents" })
    expect(screen.queryByText("What should your first agent watch?")).toBeNull()
  })

  it.each(["/agents/new", "/agents/custom/s1", "/agents/observer"])(
    "sends %s back to the Agents page",
    async (url) => {
      const { router } = agentsApp(url, off)
      await waitFor(() => {
        expect(router.state.location.pathname).toBe("/agents")
      })
      expect(
        await screen.findByRole("grid", { name: "Agents" })
      ).toBeInTheDocument()
    }
  )

  it("names the page Agents in the breadcrumb and the title", async () => {
    agentsApp("/agents", off)
    await screen.findByRole("grid", { name: "Agents" })
    const crumbs = screen.getByRole("navigation", { name: "Breadcrumb" })
    expect(within(crumbs).getAllByText("Agents").length).toBeGreaterThan(0)
    expect(within(crumbs).queryByText("Agent Studio")).toBeNull()
    expect(document.title).toBe("Agents - Observebase")
  })

  it("keeps the custom-agent pages when the built-in agent is on", async () => {
    const { router } = agentsApp("/agents/new")
    await screen.findByRole("heading", { name: "New agent", level: 1 })
    expect(router.state.location.pathname).toBe("/agents/new")
  })
})

describe("Agent page", () => {
  it("shows Observer with its numbers and everyone's recent work", async () => {
    const { calls } = agentsApp("/agents/observer", {
      "GET /agents/runs": {
        scope: "workspace",
        items: [
          run("r1", "Why is checkout slow?"),
          run("r2", "Not mine", false),
        ],
        next_cursor: null,
      },
    })
    expect(
      await screen.findByRole("heading", { name: "Observer", level: 1 })
    ).toBeInTheDocument()
    expect(screen.getByText("Runs for anyone who asks")).toBeInTheDocument()
    expect(screen.getByText("anthropic claude-opus")).toBeInTheDocument()
    expect(screen.getByText("Last 7 days, everyone")).toBeInTheDocument()
    expect(
      await screen.findByRole("link", { name: "Why is checkout slow?" })
    ).toHaveAttribute("href", "/c/r1")
    expect(screen.getByText("Not mine")).toBeInTheDocument()
    expect(
      screen.queryByRole("link", { name: "Not mine" })
    ).not.toBeInTheDocument()
    expect(screen.getAllByText("by Grace Hopper")).toHaveLength(2)
    expect(
      screen.getAllByRole("link", { name: "Checkout" })[0]
    ).toHaveAttribute("href", "/d/d1/checkout")
    expect(
      screen.getAllByRole("link", { name: "Slow carts" })[0]
    ).toHaveAttribute("href", "/o/o1")
    expect(calls("GET", "/agents/runs")[0]?.search.get("kind")).toBe("builtin")
    expect(calls("GET", "/agents/runs")[0]?.search.has("id")).toBe(false)
  })

  it("says when Observer has no model", async () => {
    agentsApp("/agents/observer", {
      "GET /agents": {
        ...overview,
        observebase_agent: { ...observerAgent, enabled: false, model: null },
      },
      "GET /agents/runs": { scope: "you", items: [], next_cursor: null },
    })
    expect(await screen.findByText("No model is connected")).toBeInTheDocument()
    expect(screen.getByText("Off")).toBeInTheDocument()
  })

  it("changes a connected agent's mode and reads the agents again", async () => {
    const { user, calls } = agentsApp(`/agents/mcp-${grantId}`, {
      "GET /agents/runs": { scope: "you", items: [], next_cursor: null },
      [`PATCH /me/grants/${grantId}`]: fixture(
        componentSchemas.ConnectedAgent,
        { id: grantId, mode: "propose" }
      ),
    })
    await user.click(
      await screen.findByRole("combobox", { name: "Mode for Claude Code" })
    )
    const before = calls("GET", "/agents/connected").length
    await user.click(await screen.findByRole("option", { name: /Propose/ }))
    await waitFor(() => {
      expect(calls("PATCH", `/me/grants/${grantId}`)[0]?.body).toEqual({
        mode: "propose",
      })
    })
    await waitFor(() => {
      expect(calls("GET", "/agents/connected").length).toBeGreaterThan(before)
    })
  })

  it("offers no way to manage a connected agent while the MCP server is off", async () => {
    const off = {
      "GET /me": fixture(componentSchemas.Me, {
        ...ada,
        ...everythingOffered,
        mcp_server: false,
      }),
    }
    const page = agentsApp(`/agents/mcp-${grantId}`, off)
    expect(
      await screen.findByRole("heading", { name: "Claude Code", level: 1 })
    ).toBeInTheDocument()
    await waitFor(() => {
      expect(
        screen.queryByRole("link", { name: "Manage in Preferences" })
      ).toBeNull()
    })
    expect(
      screen.queryByRole("combobox", { name: "Mode for Claude Code" })
    ).toBeNull()
    page.unmount()

    const { user } = agentsApp("/agents", off)
    const grid = await screen.findByRole("grid", { name: "Agents" })
    await user.click(
      await within(grid).findByRole("button", { name: "More for Claude Code" })
    )
    const menu = await screen.findByRole("menu")
    expect(
      within(menu)
        .getAllByRole("menuitem")
        .map((item) => item.textContent)
    ).toEqual(["Open"])
  })

  it("shows a connected agent with its mode, writes and runs", async () => {
    const { calls } = agentsApp(`/agents/mcp-${grantId}`, {
      "GET /agents/runs": { scope: "you", items: [], next_cursor: null },
    })
    expect(
      await screen.findByRole("heading", { name: "Claude Code", level: 1 })
    ).toBeInTheDocument()
    expect(screen.getByText("Acts for Ada Lovelace")).toBeInTheDocument()
    expect(
      screen.getByRole("combobox", { name: "Mode for Claude Code" })
    ).toBeInTheDocument()
    expect(screen.getByText("Writes in 7 days")).toBeInTheDocument()
    expect(
      screen.getByRole("link", { name: "Manage in Preferences" })
    ).toBeInTheDocument()
    await waitFor(() => {
      expect(calls("GET", "/agents/runs")[0]?.search.get("id")).toBe(grantId)
    })
    expect(calls("GET", "/agents/runs")[0]?.search.get("kind")).toBe("mcp")
  })

  it("shows a service account's runs and loads more", async () => {
    const { user, calls } = agentsApp(`/agents/sa-${accountId}`, {
      "GET /agents/runs": (request: { search: URLSearchParams }) =>
        request.search.get("cursor") === null
          ? { scope: "you", items: [run("r1", "First")], next_cursor: "c2" }
          : { scope: "you", items: [run("r2", "Second")], next_cursor: null },
    })
    expect(
      await screen.findByRole("heading", { name: "ci-bot", level: 1 })
    ).toBeInTheDocument()
    expect(screen.getByText("Service account")).toBeInTheDocument()
    expect(
      await screen.findByRole("link", { name: "First" })
    ).toBeInTheDocument()
    expect(screen.queryByText("by Grace Hopper")).not.toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Load more" }))
    expect(
      await screen.findByRole("link", { name: "Second" })
    ).toBeInTheDocument()
    expect(calls("GET", "/agents/runs")[1]?.search.get("cursor")).toBe("c2")
    expect(
      screen.queryByRole("button", { name: "Load more" })
    ).not.toBeInTheDocument()
  })

  it("offers a retry when recent work cannot be loaded", async () => {
    agentsApp("/agents/observer", {
      "GET /agents/runs": problem(500, "internal", "Down"),
    })
    expect(
      await screen.findByText("Could not load recent work")
    ).toBeInTheDocument()
  })

  it.each([
    ["an address that is no agent", "/agents/someone"],
    ["an agent that is not listed", "/agents/mcp-unknown"],
  ])("says the agent is not found for %s", async (_, url) => {
    agentsApp(url)
    expect(
      await screen.findByRole("heading", { name: "Agent not found" })
    ).toBeInTheDocument()
    expect(
      screen.getByRole("link", { name: "Back to Agent Studio" })
    ).toHaveAttribute("href", "/agents")
  })

  it.each([
    [
      problem(403, "user_session_required"),
      "The Agents page is for signed-in users.",
    ],
    [problem(500, "internal"), "Could not load this agent"],
  ])("says when the agent cannot be read", async (answer, text) => {
    agentsApp("/agents/observer", { "GET /agents": answer })
    expect(await screen.findByText(text)).toBeInTheDocument()
  })
})
