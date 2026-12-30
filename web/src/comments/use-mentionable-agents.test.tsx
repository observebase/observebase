import { screen, waitFor } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { editor, fakeApi, problem, renderSignedIn } from "@/test/signed-in"

import { useMentionableAgents } from "./use-mentionable-agents"

function Names({ enabled = true }: { enabled?: boolean }) {
  const agents = useMentionableAgents("dashboard:d1", enabled)
  return <p aria-label="Mentionable">{agents.map((a) => a.name).join(",")}</p>
}

const offered = fixture(componentSchemas.AgentsOverview, {
  agents: [
    { id: "s1", kind: "custom", name: "Checkout watcher" },
    { id: "a1", kind: "a2a", name: "Triage" },
    { id: "o1", kind: "builtin", name: "Observer" },
    { id: "c1", kind: "mcp", name: "Cursor", grant_id: "g1" },
  ],
})

function server({
  model = true,
  mcp = true,
  listed = offered,
}: { model?: boolean; mcp?: boolean; listed?: unknown } = {}) {
  return fakeApi({
    "GET /me": fixture(componentSchemas.Me, {
      ...editor,
      builtin_agent: true,
      mcp_server: mcp,
    }),
    "GET /agent": fixture(componentSchemas.AgentInfo, { available: model }),
    "GET /agents": listed,
    "GET /agents/service-accounts": fixture(
      componentSchemas.AgentServiceAccountList,
      { service_accounts: [{ id: "k1", name: "ci-bot" }], total_count: 1 }
    ),
  })
}

function names() {
  return screen.getByLabelText("Mentionable").textContent
}

describe("the agents a user may mention", () => {
  it("offers Observer first, then the agents for a comment and the service accounts", async () => {
    const api = server()
    await renderSignedIn(<Names />)
    await waitFor(() =>
      expect(names()).toBe("Observer,Checkout watcher,Triage,Cursor,ci-bot")
    )
    const [listed] = api.sent("GET", "/agents")
    expect(listed?.search.get("purpose")).toBe("comment_agent")
    expect(listed?.search.get("subject")).toBe("dashboard:d1")
  })

  it("leaves out the agents that need a model while none is connected", async () => {
    server({ model: false })
    await renderSignedIn(<Names />)
    await waitFor(() => expect(names()).toBe("Triage,Cursor,ci-bot"))
  })

  it("leaves out service accounts while the MCP server is off", async () => {
    server({ mcp: false })
    await renderSignedIn(<Names />)
    await waitFor(() =>
      expect(names()).toBe("Observer,Checkout watcher,Triage,Cursor")
    )
  })

  it("keeps Observer when the agents cannot be listed", async () => {
    server({ listed: problem(500, "internal", "database is down") })
    await renderSignedIn(<Names />)
    await waitFor(() => expect(names()).toBe("Observer,ci-bot"))
  })

  it("asks for nothing where nobody can be mentioned", async () => {
    const api = server()
    await renderSignedIn(<Names enabled={false} />)
    await waitFor(() => expect(api.sent("GET", "/me")).toHaveLength(1))
    expect(api.sent("GET", "/agents")).toHaveLength(0)
    expect(names()).toBe("")
  })
})
