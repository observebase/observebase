import { screen, waitFor } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { editor, fakeApi, problem, renderSignedIn } from "@/test/signed-in"

import { ExampleChips } from "./example-chips"
import { NoAgentNote } from "./no-agent-note"
import { RecentChats } from "./recent-chats"

const agentOn = fixture(componentSchemas.AgentInfo, { available: true })

const datasources = {
  datasources: [
    fixture(componentSchemas.DatasourceStatus, {
      uid: "prom",
      type: "prometheus",
      name: "Prometheus",
      healthy: true,
    }),
  ],
}

const dashboards = {
  dashboards: [
    fixture(componentSchemas.DashboardListItem, {
      id: "d1",
      title: "Checkout",
      permissions: { comment: true, edit: true, manage: false, create: false },
      updated_by: { id: editor.id, name: editor.name },
    }),
  ],
  next_cursor: null,
  total_count: 1,
}

function chat(id: string, patch: object = {}) {
  return fixture(componentSchemas.Chat, {
    id,
    title: `Chat ${id}`,
    dashboard_id: null,
    last_turn: null,
    scope: null,
    last_turn_at: "2026-11-25T09:00:00Z",
    ...patch,
  })
}

describe("RecentChats", () => {
  it("lists the latest chats by kind and state", async () => {
    const api = fakeApi({
      "GET /chats": {
        chats: [
          chat("c1"),
          chat("c2", {
            dashboard_id: "d1",
            last_turn: fixture(componentSchemas.ChatTurnSummary, {
              state: "running",
              investigation: false,
            }),
          }),
          chat("c3", {
            last_turn: fixture(componentSchemas.ChatTurnSummary, {
              state: "succeeded",
              investigation: true,
            }),
          }),
        ],
        next_cursor: null,
      },
    })
    await renderSignedIn(<RecentChats />)
    expect(
      await screen.findByRole("link", { name: /Chat c1/ })
    ).toHaveAttribute("href", "/chats/c1")
    expect(screen.getByRole("img", { name: "Ask" })).toBeInTheDocument()
    expect(
      screen.getByRole("img", { name: "About a dashboard" })
    ).toBeInTheDocument()
    expect(
      screen.getByRole("img", { name: "Investigation" })
    ).toBeInTheDocument()
    expect(screen.getByRole("link", { name: /Chat c2/ })).toHaveTextContent(
      "Running"
    )
    expect(screen.getByRole("link", { name: "All chats" })).toHaveAttribute(
      "href",
      "/chats"
    )
    expect(api.requests[0]?.search.get("limit")).toBe("5")
  })

  it("lists only the chats about one signal on its start page", async () => {
    const about = (signal: "logs" | "traces") =>
      fixture(componentSchemas.Scope, {
        from: null,
        to: null,
        time_zone: null,
        as_of: null,
        signal,
      })
    const api = fakeApi({
      "GET /chats": {
        chats: [
          chat("c1", { scope: about("traces") }),
          chat("c2", { scope: about("logs") }),
          chat("c3"),
        ],
        next_cursor: null,
      },
    })
    await renderSignedIn(<RecentChats signal="logs" />)
    expect(
      await screen.findByRole("heading", {
        name: "Your recent chats about logs",
      })
    ).toBeInTheDocument()
    expect(
      await screen.findByRole("link", { name: /Chat c2/ })
    ).toBeInTheDocument()
    expect(screen.queryByRole("link", { name: /Chat c1/ })).toBeNull()
    expect(screen.queryByRole("link", { name: /Chat c3/ })).toBeNull()
    expect(api.requests[0]?.search.get("limit")).toBe("50")
  })

  it("hides itself with no chats and retries a failed list", async () => {
    let calls = 0
    fakeApi({
      "GET /chats": () =>
        ++calls === 1
          ? problem(500, "internal")
          : { chats: [], next_cursor: null },
    })
    const { user } = await renderSignedIn(<RecentChats />)
    expect(
      await screen.findByText("Could not load recent chats.")
    ).toBeVisible()
    await user.click(screen.getByRole("button", { name: "Retry" }))
    await waitFor(() =>
      expect(screen.queryByText("Your recent chats")).toBeNull()
    )
  })
})

describe("ExampleChips", () => {
  it("asks an example question in a new chat", async () => {
    const api = fakeApi({
      "GET /agent": agentOn,
      "GET /datasources": datasources,
      "GET /dashboards": dashboards,
      "POST /runs": {
        request: fixture(componentSchemas.AgentRequest, {
          id: "r9",
          chat_id: null,
        }),
      },
    })
    const { user, router } = await renderSignedIn(<ExampleChips />)
    const group = await screen.findByRole("group", { name: "Example prompts" })
    expect(group).toBeVisible()
    await user.click(
      screen.getByRole("button", {
        name: "Which routes are slowest right now?",
      })
    )
    await waitFor(() =>
      expect(router.state.location.pathname).toBe("/chats/r9")
    )
    expect(api.sent("POST", "/runs")[0]?.body).toMatchObject({
      prompt: "Which routes are slowest right now?",
      kind: "ask",
    })
  })

  it("opens a change to one's own dashboard in the composer", async () => {
    fakeApi({
      "GET /agent": agentOn,
      "GET /datasources": datasources,
      "GET /dashboards": dashboards,
    })
    const { user, router } = await renderSignedIn(<ExampleChips />)
    await user.click(
      await screen.findByRole("button", {
        name: "Add a latency row to Checkout",
      })
    )
    await waitFor(() =>
      expect(router.state.location.search).toMatchObject({
        prompt: "Add a latency row to Checkout",
        dashboard: "d1",
      })
    )
  })

  it("reports an example that could not be sent", async () => {
    const { Toaster } = await import("@/components/ui/sonner")
    fakeApi({
      "GET /agent": agentOn,
      "GET /datasources": datasources,
      "GET /dashboards": dashboards,
      "POST /runs": problem(429, "too_many_requests", "too many runs"),
    })
    const { user } = await renderSignedIn(
      <>
        <Toaster />
        <ExampleChips />
      </>
    )
    await user.click(
      await screen.findByRole("button", {
        name: "Which routes are slowest right now?",
      })
    )
    expect(
      await screen.findByText(/Too many runs\. Try again when one finishes\./)
    ).toBeInTheDocument()
  })

  it("shows nothing while no model is connected", async () => {
    fakeApi({
      "GET /agent": { ...agentOn, available: false },
      "GET /datasources": datasources,
      "GET /dashboards": dashboards,
    })
    await renderSignedIn(<ExampleChips />)
    await waitFor(() => expect(screen.queryByRole("group")).toBeNull())
  })
})

describe("NoAgentNote", () => {
  it("says no model is connected and offers no settings link below Admin", async () => {
    fakeApi({})
    await renderSignedIn(<NoAgentNote />)
    expect(screen.getByText("No model is connected.")).toBeVisible()
    expect(screen.getByText("Only an Admin can connect one.")).toBeVisible()
    expect(screen.queryByRole("link", { name: "Connect a model" })).toBeNull()
  })

  it("links an Admin to Settings > Agents and models", async () => {
    fakeApi({})
    await renderSignedIn(<NoAgentNote />, {
      principal: { ...editor, role: "admin" },
    })
    expect(
      screen.getByRole("link", { name: "Connect a model" })
    ).toHaveAttribute("href", "/settings#agents-and-models")
    expect(screen.queryByText("Only an Admin can connect one.")).toBeNull()
  })

  it("says the built-in agent is off and links to connecting one, with no provider advice", async () => {
    fakeApi({
      "GET /me": fixture(componentSchemas.Me, {
        ...editor,
        builtin_agent: false,
        studio: false,
        mcp_server: true,
      }),
    })
    await renderSignedIn(<NoAgentNote />)
    expect(await screen.findByText("The built-in agent is off.")).toBeVisible()
    expect(
      screen.getByRole("link", { name: "Connect an agent" })
    ).toHaveAttribute("href", "/agents?connect=1")
    expect(screen.queryByText("OBSERVEBASE_LLM_PROVIDER")).toBeNull()
    expect(screen.queryByText("No model is connected.")).toBeNull()
  })
})
