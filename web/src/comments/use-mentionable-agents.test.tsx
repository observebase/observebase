import { screen, waitFor } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { editor, fakeApi, renderSignedIn } from "@/test/signed-in"

import { useMentionableAgents } from "./use-mentionable-agents"

function Names() {
  const agents = useMentionableAgents()
  return <p aria-label="Mentionable">{agents.map((a) => a.name).join(",")}</p>
}

const triage = "0a1b2c3d-0000-4000-8000-000000000005"

function a2aAgents() {
  return fixture(componentSchemas.AgentsOverview, {
    observebase_agent: null,
    agents: [
      fixture(componentSchemas.AgentListItem, {
        id: triage,
        kind: "a2a",
        name: "Triage",
        state: "active",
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
      }),
    ],
    next_cursor: null,
    total_count: 1,
  })
}

function server(builtinAgent: boolean, role: "admin" | "editor" = "admin") {
  return fakeApi({
    "GET /me": fixture(componentSchemas.Me, {
      ...editor,
      role,
      builtin_agent: builtinAgent,
      studio: builtinAgent,
    }),
    "GET /agent": fixture(componentSchemas.AgentInfo, { available: true }),
    "GET /grants": { grants: [], next_cursor: null },
    "GET /agents": a2aAgents(),
  })
}

describe("the agents a user may mention", () => {
  it("offers Observer when the built-in agent is on", async () => {
    server(true)
    await renderSignedIn(<Names />)
    await waitFor(() =>
      expect(screen.getByLabelText("Mentionable")).toHaveTextContent("Observer")
    )
  })

  it("leaves Observer out when the built-in agent is off", async () => {
    const api = server(false)
    await renderSignedIn(<Names />)
    await waitFor(() => expect(api.sent("GET", "/agent")).toHaveLength(1))
    await waitFor(() => expect(api.sent("GET", "/me")).toHaveLength(1))
    await new Promise((resolve) => setTimeout(resolve, 50))
    expect(screen.getByLabelText("Mentionable")).not.toHaveTextContent(
      "Observer"
    )
  })

  it("offers the active A2A agents the user sees", async () => {
    const api = server(true)
    await renderSignedIn(<Names />)
    await waitFor(() =>
      expect(screen.getByLabelText("Mentionable")).toHaveTextContent("Triage")
    )
    const [listed] = api.sent("GET", "/agents")
    expect(listed?.search.get("kind")).toBe("a2a")
    expect(listed?.search.get("state")).toBe("active")
  })

  it("does not ask for A2A agents of someone who may not run them", async () => {
    const api = server(true, "editor")
    await renderSignedIn(<Names />)
    await waitFor(() =>
      expect(screen.getByLabelText("Mentionable")).toHaveTextContent("Observer")
    )
    await waitFor(() => expect(api.sent("GET", "/me")).toHaveLength(1))
    await new Promise((resolve) => setTimeout(resolve, 50))
    expect(api.sent("GET", "/agents")).toHaveLength(0)
    expect(screen.getByLabelText("Mentionable")).not.toHaveTextContent("Triage")
  })

  it.each([true, false])(
    "offers agents that connect over MCP, while the MCP server is on: %s",
    async (on) => {
      fakeApi({
        "GET /me": fixture(componentSchemas.Me, {
          ...editor,
          builtin_agent: true,
          mcp_server: on,
        }),
        "GET /agent": fixture(componentSchemas.AgentInfo, { available: true }),
        "GET /agents/connected": fixture(componentSchemas.AgentConnectedList, {
          connected: [{ grant_id: "g1", client_name: "Cursor" }],
          total_count: 1,
        }),
        "GET /agents/service-accounts": fixture(
          componentSchemas.AgentServiceAccountList,
          { service_accounts: [{ id: "s1", name: "ci-bot" }], total_count: 1 }
        ),
      })
      await renderSignedIn(<Names />)
      await waitFor(() =>
        expect(screen.getByLabelText("Mentionable").textContent).toBe(
          on ? "Observer,Cursor,ci-bot" : "Observer"
        )
      )
    }
  )
})
