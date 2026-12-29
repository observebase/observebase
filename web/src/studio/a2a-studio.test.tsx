import { screen, waitFor, within } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { isRecord } from "@/lib/parse"
import { fixture } from "@/test/api-fixtures"
import { chatMessages } from "@/test/chat-messages"
import { pageOf } from "@/test/paged"
import { asRole, problem, renderApp, type Routes } from "@/test/web-app"
import { openMenu, pickAction } from "@/test/menus"

import type { CustomAgent } from "./queries"

const agentId = "0a1b2c3d-0000-4000-8000-0000000000f1"

const connection: NonNullable<CustomAgent["a2a"]> = {
  card_url: "https://incidents.acme.internal/.well-known/agent-card.json",
  binding: "JSONRPC",
  endpoint_url: "https://incidents.acme.internal/a2a",
  skills: [
    { id: "triage", name: "Triage an alert", description: "" },
    { id: "page", name: "Page on-call", description: "" },
  ],
  auth_kind: "bearer",
  secret_set: true,
  role: "viewer",
  write_mode: "propose",
  allow_private: false,
  card_fetched_at: "2026-12-10T10:00:00Z",
}

function a2aAgent(patch: Record<string, unknown> = {}) {
  return fixture(componentSchemas.CustomAgent, {
    id: agentId,
    name: "Incident bot",
    owner: { kind: "user", id: "u1", name: "Sam King" },
    instructions: "",
    datasource_uids: [],
    folder_ids: [],
    tools: [],
    tell: { users: [], teams: [] },
    model: null,
    effort: null,
    activation: "manual",
    cost_cap_usd: 0,
    monthly_cap_usd: 0,
    spent_this_month_usd: 0,
    state: "active",
    state_changed_at: "2026-12-10T10:00:00Z",
    observation_id: null,
    allowed_actions: ["update", "pause", "delete"],
    runs: null,
    protocol: "a2a",
    a2a: connection,
    ...patch,
  })
}

const cardPreview = {
  name: "Incident bot",
  description: "Handles incidents",
  binding: "JSONRPC",
  endpoint_url: "https://incidents.acme.internal/a2a",
  streaming: true,
  skills: [
    { id: "triage", name: "Triage an alert", description: "" },
    { id: "page", name: "Page on-call", description: "" },
  ],
}

function listItem(patch: Record<string, unknown> = {}) {
  return fixture(componentSchemas.AgentListItem, {
    id: agentId,
    kind: "a2a",
    name: "Incident bot",
    state: "unreachable",
    owner: { kind: "user", id: "u1", name: "Sam King" },
    last_run: null,
    month_cost_usd: null,
    month_unpriced_runs: 0,
    presence: null,
    last_seen_at: null,
    updated_at: "2026-12-10T10:00:00Z",
    monthly_cap_usd: 50,
    triggers: [],
    trigger_count: 0,
    role: "editor",
    endpoint_host: "agent.example",
    write_mode: "propose",
    connected_at: null,
    ...patch,
  })
}

function overview(agents: ReturnType<typeof listItem>[]) {
  return fixture(componentSchemas.AgentsOverview, {
    observebase_agent: null,
    agents,
    next_cursor: null,
    total_count: agents.length,
  })
}

function app(url: string, routes: Routes = {}, role = asRole("admin")) {
  return renderApp(url, {
    principal: role,
    routes: {
      "GET /agents": overview([listItem()]),
      "GET /agents/connected": pageOf("connected", []),
      ...routes,
    },
  })
}

afterEach(() => {
  vi.unstubAllGlobals()
})

describe("A2A agents in Agent Studio", () => {
  it("lists an A2A agent with its endpoint and links it to its page", async () => {
    app("/agents")
    const grid = await screen.findByRole("grid", { name: "Agents" })
    expect(
      within(grid).getByRole("link", { name: "Incident bot" })
    ).toHaveAttribute("href", `/agents/custom/${agentId}`)
    expect(within(grid).getByText("A2A")).toBeInTheDocument()
    expect(within(grid).getByText("Sam King")).toBeInTheDocument()
    expect(within(grid).getByText("Unreachable")).toBeInTheDocument()
    expect(
      within(grid).getByText("agent.example · proposes")
    ).toBeInTheDocument()
  })

  it("adds an A2A agent from its card and shows the card it read", async () => {
    const { user, calls, queryClient } = app("/agents", {
      "GET /agents": overview([]),
      "POST /custom-agents": a2aAgent(),
      "POST /custom-agents/a2a-card": Response.json(cardPreview),
    })
    await user.click(
      await screen.findByRole("button", { name: "Connect an agent" })
    )
    const panel = await screen.findByRole("complementary", {
      name: "Connect an agent",
    })
    await user.click(within(panel).getByRole("tab", { name: "A2A agent" }))
    expect(
      within(panel).getByRole("tab", { name: "A2A agent" })
    ).toHaveAttribute("aria-selected", "true")
    expect(
      within(panel)
        .getAllByRole("button", { name: /^(Cancel|Add agent)$/ })
        .map((button) => button.textContent)
    ).toEqual(["Cancel", "Add agent"])
    await user.click(within(panel).getByRole("button", { name: "Add agent" }))
    expect(
      await within(panel).findByText(
        "Enter the agent card URL or the agent's base URL."
      )
    ).toBeInTheDocument()
    await user.type(
      within(panel).getByLabelText("Agent card URL"),
      "https://incidents.acme.internal"
    )
    expect(within(panel).getByLabelText("Sign-in")).toHaveTextContent(/^None/)
    await user.click(within(panel).getByLabelText("Sign-in"))
    const read = await within(panel).findByRole("region", {
      name: "Incident bot card",
    })
    expect(within(read).getByText("Card read")).toBeInTheDocument()
    expect(
      within(read).getByText("A2A 1.0 · JSON-RPC · streaming")
    ).toBeInTheDocument()
    expect(
      within(read).queryByText("https://incidents.acme.internal/a2a")
    ).toBeNull()
    expect(within(read).getByText("Triage an alert")).toBeInTheDocument()
    expect(within(read).getByText("Page on-call")).toBeInTheDocument()
    expect(calls("POST", "/custom-agents/a2a-card")).toHaveLength(1)
    expect(calls("POST", "/custom-agents/a2a-card")[0]?.body).toEqual({
      card_url: "https://incidents.acme.internal",
      allow_private: false,
    })
    await user.click(
      await screen.findByRole("option", { name: "Bearer token" })
    )
    await user.type(within(panel).getByLabelText("Token"), "s3cret")
    await user.click(
      within(panel).getByRole("radio", { name: "Written directly" })
    )
    await user.click(within(panel).getByRole("button", { name: "Add agent" }))
    const card = await within(panel).findByRole("region", {
      name: "Incident bot agent card",
    })
    expect(within(card).getByText("A2A 1.0 · JSON-RPC")).toBeInTheDocument()
    expect(within(card).getByText("Triage an alert")).toBeInTheDocument()
    expect(calls("POST", "/custom-agents")[0]?.body).toEqual({
      protocol: "a2a",
      card_url: "https://incidents.acme.internal",
      auth_kind: "bearer",
      secret: "s3cret",
      role: "viewer",
      write_mode: "direct",
      allow_private: false,
    })
    await user.click(within(panel).getByRole("button", { name: "Done" }))
    await waitFor(() => {
      expect(
        screen.queryByRole("complementary", { name: "Connect an agent" })
      ).toBeNull()
    })
    await waitFor(() => {
      expect(queryClient.getMutationCache().getAll()).toHaveLength(0)
    })
  })

  it("says in short words why a card cannot be read, and reads it again when private addresses are allowed", async () => {
    const { user, calls } = app("/agents?connect=a2a", {
      "POST /custom-agents/a2a-card": (call: { body: unknown }) =>
        isRecord(call.body) && call.body.allow_private === true
          ? Response.json(cardPreview)
          : problem(
              422,
              "a2a_card_refused",
              "the agent's address is private or blocked; an Admin may set allow_private for an agent on a private network"
            ),
    })
    const panel = await screen.findByRole("complementary", {
      name: "Connect an agent",
    })
    const url = within(panel).getByLabelText("Agent card URL")
    await user.type(url, "https://10.0.0.5")
    await user.tab()
    expect(
      await within(panel).findByText(
        "The agent's address is private or blocked; an Admin may set allow_private for an agent on a private network."
      )
    ).toBeInTheDocument()
    expect(url).toHaveAttribute("aria-invalid", "true")
    await user.click(url)
    await user.tab()
    await waitFor(() => {
      expect(calls("POST", "/custom-agents/a2a-card")).toHaveLength(2)
    })
    await user.click(
      within(panel).getByRole("checkbox", {
        name: "Allow private network addresses",
      })
    )
    expect(
      await within(panel).findByRole("region", { name: "Incident bot card" })
    ).toBeInTheDocument()
    expect(within(panel).queryByText(/private or blocked/)).toBeNull()
    expect(calls("POST", "/custom-agents/a2a-card")[2]?.body).toEqual({
      card_url: "https://10.0.0.5",
      allow_private: true,
    })
    expect(url).toHaveAttribute("aria-invalid", "false")
    await user.click(url)
    await user.tab()
    expect(calls("POST", "/custom-agents/a2a-card")).toHaveLength(3)
    await user.type(url, "/x")
    expect(
      within(panel).queryByRole("region", { name: "Incident bot card" })
    ).toBeNull()
  })

  it("still adds the agent when the card could not be read", async () => {
    const { user, calls } = app("/agents?connect=a2a", {
      "POST /custom-agents/a2a-card": problem(422, "a2a_card_unreachable"),
      "POST /custom-agents": problem(422, "a2a_card_unreachable"),
    })
    const panel = await screen.findByRole("complementary", {
      name: "Connect an agent",
    })
    await user.type(
      within(panel).getByLabelText("Agent card URL"),
      "https://down.example"
    )
    await user.click(within(panel).getByRole("button", { name: "Add agent" }))
    expect(
      await within(panel).findByText("The card could not be read.")
    ).toBeInTheDocument()
    await waitFor(() => {
      expect(calls("POST", "/custom-agents")).toHaveLength(1)
    })
    const messages = within(panel).getAllByText("The card could not be read.")
    expect(messages).toHaveLength(1)
  })

  it("forgets the card it read when the tab is left and entered again", async () => {
    const { user } = app("/agents?connect=a2a", {
      "POST /custom-agents/a2a-card": Response.json(cardPreview),
    })
    const panel = await screen.findByRole("complementary", {
      name: "Connect an agent",
    })
    await user.type(
      within(panel).getByLabelText("Agent card URL"),
      "https://incidents.acme.internal"
    )
    await user.tab()
    expect(
      await within(panel).findByRole("region", { name: "Incident bot card" })
    ).toBeInTheDocument()
    await user.click(within(panel).getByRole("tab", { name: "MCP client" }))
    await user.click(within(panel).getByRole("tab", { name: "A2A agent" }))
    expect(within(panel).getByLabelText("Agent card URL")).toHaveValue("")
    expect(
      within(panel).queryByRole("region", { name: "Incident bot card" })
    ).toBeNull()
  })

  it("tells an Editor that only an Admin adds one", async () => {
    app("/agents?connect=a2a", {}, asRole("editor"))
    const panel = await screen.findByRole("complementary", {
      name: "Connect an agent",
    })
    expect(
      within(panel).getByText("Only an Admin adds an A2A agent.")
    ).toBeInTheDocument()
    expect(
      within(panel).queryByRole("button", { name: "Add agent" })
    ).toBeNull()
  })
})

describe("A2A agent page", () => {
  it("opens as the agent's chat with no box to ask it", async () => {
    const { user } = app(`/agents/custom/${agentId}`, {
      [`GET /custom-agents/${agentId}`]: a2aAgent({ chat_id: "c1" }),
      "POST /chats": fixture(componentSchemas.Chat, {
        id: "c2",
        subject: { kind: "agent", id: agentId },
      }),
      "GET /chats/c2/messages": chatMessages([], { chat_id: "c2" }),
      [`GET /custom-agents/${agentId}/threads`]: {
        threads: [],
        next_cursor: null,
      },
    })
    expect(
      await screen.findByRole("region", { name: "Conversation" })
    ).toBeInTheDocument()
    expect(screen.queryByRole("tab")).toBeNull()
    expect(screen.queryByRole("textbox")).toBeNull()
    await openMenu(user)
    expect(screen.getByRole("menuitem", { name: "Setup" })).toHaveAttribute(
      "href",
      `/agents/custom/${agentId}/setup`
    )
  })

  it("shows the connection and rotates the secret alone", async () => {
    const { user, calls } = app(`/agents/custom/${agentId}/setup`, {
      [`GET /custom-agents/${agentId}`]: a2aAgent(),
      [`PATCH /custom-agents/${agentId}`]: a2aAgent(),
    })
    expect(
      await screen.findByRole("heading", { name: "Setup of Incident bot" })
    ).toBeInTheDocument()
    expect(
      screen.getByText("Bearer token, with a stored secret")
    ).toBeInTheDocument()
    expect(screen.getByText("Proposed for a user to apply")).toBeInTheDocument()
    expect(screen.queryByText("Instructions")).toBeNull()
    await pickAction(user, "Edit")
    const panel = await screen.findByRole("complementary", {
      name: "Edit Incident bot",
    })
    await user.type(within(panel).getByLabelText("Token"), "rotated")
    await user.click(
      within(panel).getByRole("checkbox", { name: "Read the agent card again" })
    )
    await user.click(within(panel).getByRole("button", { name: "Save agent" }))
    await waitFor(() => {
      expect(calls("PATCH", `/custom-agents/${agentId}`)[0]?.body).toEqual({
        secret: "rotated",
        refresh_card: true,
      })
    })
  })

  it("shows the server's reason when a change needs the secret again", async () => {
    const { user } = app(`/agents/custom/${agentId}/setup`, {
      [`GET /custom-agents/${agentId}`]: a2aAgent(),
      [`PATCH /custom-agents/${agentId}`]: problem(422, "a2a_secret_needed"),
    })
    await pickAction(user, "Edit")
    const panel = await screen.findByRole("complementary", {
      name: "Edit Incident bot",
    })
    const url = within(panel).getByLabelText("Agent card URL")
    await user.clear(url)
    await user.type(url, "https://moved.example")
    await user.click(within(panel).getByRole("button", { name: "Save agent" }))
    expect(
      await within(panel).findByText(/Enter the secret again/)
    ).toBeInTheDocument()
  })
})
