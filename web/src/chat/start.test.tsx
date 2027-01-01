import { screen, waitFor, within } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { editor, fakeApi, problem, renderSignedIn } from "@/test/signed-in"

import { NoAgentNote } from "./no-agent-note"
import { RecentChats } from "./recent-chats"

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
            dashboard_title: "Checkout",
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
    const built = screen.getByRole("link", { name: "Chat c2" }).closest("li")!
    expect(built).toHaveTextContent("Running")
    expect(
      within(built).getByRole("link", { name: "Checkout" })
    ).toHaveAttribute("href", expect.stringMatching(/^\/d\/d1/))
    expect(api.requests[0]?.search.get("started_at_home")).toBe("true")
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
