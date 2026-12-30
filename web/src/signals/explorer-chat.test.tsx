import { useState, type ReactNode } from "react"
import { screen, waitFor, within } from "@testing-library/react"
import { describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { chatMessage, chatMessages } from "@/test/chat-messages"
import { pageOf } from "@/test/paged"
import { fakeApi, renderSignedIn } from "@/test/signed-in"
import { ActionsHostContext } from "@/shell/top-row-actions"
import { LeadHostContext } from "@/shell/top-row-lead"

import type { ChatOrigin } from "./chat-origin"
import { ExplorerChat } from "./explorer-chat"
import type { ExplorerView } from "./explorer-context"

const view: ExplorerView = {
  signal: "logs",
  datasourceUid: "loki",
  datasourceType: "loki",
  query: '{service="payment"} |= "timeout"',
  range: { from: "now-1h", to: "now" },
  found: "418 lines",
}

function Bar({ children }: { children: ReactNode }) {
  const [lead, setLead] = useState<HTMLElement | null>(null)
  const [actions, setActions] = useState<HTMLElement | null>(null)
  return (
    <LeadHostContext value={lead}>
      <ActionsHostContext value={actions}>
        <div ref={setLead} aria-label="Lead" />
        <div ref={setActions} role="toolbar" aria-label="Page actions" />
        {children}
      </ActionsHostContext>
    </LeadHostContext>
  )
}

function serve() {
  return fakeApi({
    "GET /agent": fixture(componentSchemas.AgentInfo, {
      available: true,
      model: "m1",
      effort: null,
    }),
    "GET /datasources": pageOf("datasources", []),
    "GET /chats/c1": fixture(componentSchemas.ChatDetail, {
      chat: { id: "c1", title: "Payment timeouts since the deploy" },
      turns: [],
    }),
    "GET /chats/c1/messages": chatMessages([
      chatMessage({ id: "m1", body: "Show me just the charge timeouts" }),
    ]),
    "POST /runs": {
      request: fixture(componentSchemas.AgentRequest, {
        id: "r9",
        chat_id: "c1",
        status: "queued",
      }),
    },
  })
}

describe("the explorer's chat", () => {
  it("shows the chat in the panel with a back button to the message", async () => {
    serve()
    await renderSignedIn(
      <Bar>
        <ExplorerChat
          search={{ chat: "c1", message: "m1" }}
          update={vi.fn()}
          view={view}
        />
      </Bar>
    )
    expect(
      await screen.findByText("Show me just the charge timeouts")
    ).toBeVisible()
    expect(
      screen.getByRole("heading", { name: "Payment timeouts since the deploy" })
    ).toBeVisible()
    expect(
      screen.getByRole("link", { name: "Back to the chat" })
    ).toHaveAttribute("href", "/chats/c1?message=m1")
    expect(
      screen.getByRole("link", { name: "Open the chat as a page" })
    ).toHaveAttribute("href", "/chats/c1")
  })

  it("carries the results chip and posts the query and range to the same chat", async () => {
    const api = serve()
    const { user } = await renderSignedIn(
      <Bar>
        <ExplorerChat
          search={{ chat: "c1", message: "m1" }}
          update={vi.fn()}
          view={view}
        />
      </Bar>
    )
    const context = await screen.findByRole("list", { name: "Context" })
    expect(within(context).getByText("These results · 418 lines")).toBeVisible()
    await user.type(
      screen.getByRole("textbox", { name: "Message the agent" }),
      "Do the retries succeed?{Enter}"
    )
    await waitFor(() => expect(api.sent("POST", "/runs")).toHaveLength(1))
    expect(api.sent("POST", "/runs")[0]?.body).toMatchObject({
      chat_id: "c1",
      from: "now-1h",
      to: "now",
      prompt: "Do the retries succeed?",
      context: [
        { kind: "datasource", id: "loki" },
        {
          kind: "query",
          parent_id: "loki",
          language: "logql",
          query: '{service="payment"} |= "timeout"',
          from: "now-1h",
          to: "now",
        },
      ],
    })
  })

  it("opens a new chat scoped to the signal when there is no chat yet", async () => {
    const api = serve()
    const update = vi.fn()
    const { user } = await renderSignedIn(
      <Bar>
        <Remembering start={{}} onUpdate={update} />
      </Bar>
    )
    expect(screen.queryByRole("link", { name: "Back to the chat" })).toBeNull()
    await user.click(
      await screen.findByRole("button", { name: "Chat panel, hidden" })
    )
    await waitFor(() =>
      expect(
        screen.getByRole("textbox", { name: "Message the agent" })
      ).toHaveFocus()
    )
    await user.keyboard("What changed?{Enter}")
    await waitFor(() => expect(api.sent("POST", "/runs")).toHaveLength(1))
    expect(api.sent("POST", "/runs")[0]?.body).toMatchObject({
      datasource_uids: ["loki"],
      signal: "logs",
      kind: "auto",
    })
    await waitFor(() =>
      expect(update).toHaveBeenCalledWith({
        chat: "c1",
        message: undefined,
        chat_panel: undefined,
      })
    )
  })

  it("hides the panel from the Chat toggle and keeps that in the address", async () => {
    serve()
    const update = vi.fn()
    const { user } = await renderSignedIn(
      <Bar>
        <Remembering start={{ chat: "c1" }} onUpdate={update} />
      </Bar>
    )
    const toggle = await screen.findByRole("button", {
      name: "Chat panel, shown",
    })
    await user.click(toggle)
    expect(
      await screen.findByRole("button", { name: "Chat panel, hidden" })
    ).toHaveAttribute("aria-pressed", "false")
    expect(screen.queryByRole("region", { name: "Conversation" })).toBeNull()
    expect(update).toHaveBeenCalledWith({ chat_panel: "closed" })
  })

  it("reopens the panel from the address", async () => {
    serve()
    await renderSignedIn(
      <Bar>
        <ExplorerChat
          search={{ chat_panel: "open" }}
          update={vi.fn()}
          view={view}
        />
      </Bar>
    )
    expect(
      await screen.findByRole("button", { name: "Chat panel, shown" })
    ).toHaveAttribute("aria-pressed", "true")
  })
})

describe("the explorer's chat while a run goes", () => {
  function serveRunning() {
    const run = fixture(componentSchemas.AgentRequest, {
      id: "r1",
      chat_id: "c1",
      status: "running",
      state: "running",
      can_cancel: true,
      thread_id: null,
      waits_until: null,
      requested_by: { id: "u1", kind: "user", name: "Ada" },
    })
    return fakeApi({
      "GET /agent": fixture(componentSchemas.AgentInfo, { available: true }),
      "GET /datasources": pageOf("datasources", []),
      "GET /runs/r1": { request: run },
      "GET /chats/c1": fixture(componentSchemas.ChatDetail, {
        chat: { id: "c1", queued_turn: null },
        turns: [run],
      }),
      "GET /chats/c1/messages": chatMessages([
        chatMessage({
          id: "m1",
          body: "Show me just the charge timeouts",
          run: { id: "r1", kind: "ask", state: "running" },
        }),
      ]),
      "PUT /chats/c1/queued-turn": fixture(componentSchemas.Chat, { id: "c1" }),
    })
  }

  it("stops the run and queues a follow-up, like the chat page", async () => {
    const api = serveRunning()
    const { user } = await renderSignedIn(
      <Bar>
        <ExplorerChat search={{ chat: "c1" }} update={vi.fn()} view={view} />
      </Bar>
    )
    expect(
      await screen.findByRole("button", { name: "Stop the run" })
    ).toBeVisible()
    await user.type(
      screen.getByRole("textbox", { name: "Message the agent" }),
      "only over 500 USD"
    )
    await user.click(screen.getByRole("button", { name: "Queue a follow-up" }))
    await waitFor(() =>
      expect(api.sent("PUT", "/chats/c1/queued-turn")).toHaveLength(1)
    )
    expect(api.sent("PUT", "/chats/c1/queued-turn")[0]?.body).toMatchObject({
      prompt: "only over 500 USD",
      context: [
        { kind: "datasource", id: "loki" },
        { kind: "query", parent_id: "loki" },
        { kind: "time_range" },
      ],
    })
  })
})

function Remembering({
  start,
  onUpdate,
}: {
  start: ChatOrigin
  onUpdate: (patch: ChatOrigin) => void
}) {
  const [search, setSearch] = useState(start)
  return (
    <ExplorerChat
      search={search}
      update={(patch) => {
        onUpdate(patch)
        setSearch((current) => ({ ...current, ...patch }))
      }}
      view={view}
    />
  )
}

function Switching({ queries }: { queries: string[] }) {
  const [at, setAt] = useState(0)
  return (
    <>
      <button type="button" onClick={() => setAt(at + 1)}>
        Next query
      </button>
      <ExplorerChat
        search={{ chat: "c1" }}
        update={vi.fn()}
        view={{ ...view, query: queries[at] }}
      />
    </>
  )
}

describe("the results chip", () => {
  it("says the query is too long and sends no query reference for it", async () => {
    const api = serve()
    const { user } = await renderSignedIn(
      <Bar>
        <ExplorerChat
          search={{ chat: "c1" }}
          update={vi.fn()}
          view={{ ...view, query: "x".repeat(1001) }}
        />
      </Bar>
    )
    const context = await screen.findByRole("list", { name: "Context" })
    expect(within(context).getByText("Query too long")).toBeVisible()
    expect(within(context).queryByText(/These results/)).toBeNull()
    await user.type(
      screen.getByRole("textbox", { name: "Message the agent" }),
      "What now?{Enter}"
    )
    await waitFor(() => expect(api.sent("POST", "/runs")).toHaveLength(1))
    expect(api.sent("POST", "/runs")[0]?.body).toMatchObject({
      context: [{ kind: "datasource", id: "loki" }],
    })
  })

  it("comes back with a new query after it was removed", async () => {
    serve()
    const { user } = await renderSignedIn(
      <Bar>
        <Switching queries={["first", "second"]} />
      </Bar>
    )
    await user.click(
      await screen.findByRole("button", { name: "Remove these results" })
    )
    expect(screen.queryByRole("list", { name: "Context" })).toBeNull()
    await user.click(screen.getByRole("button", { name: "Next query" }))
    const context = await screen.findByRole("list", { name: "Context" })
    expect(within(context).getByText("These results · 418 lines")).toBeVisible()
  })

  it("sends a range over 400 days as its last 400 days", async () => {
    const api = serve()
    const day = 86_400_000
    const end = Date.parse("2026-12-12T12:00:00Z")
    const { user } = await renderSignedIn(
      <Bar>
        <ExplorerChat
          search={{ chat: "c1" }}
          update={vi.fn()}
          view={{
            ...view,
            range: { from: String(end - 900 * day), to: String(end) },
          }}
        />
      </Bar>
    )
    await user.type(
      await screen.findByRole("textbox", { name: "Message the agent" }),
      "Longer ago?{Enter}"
    )
    await waitFor(() => expect(api.sent("POST", "/runs")).toHaveLength(1))
    expect(api.sent("POST", "/runs")[0]?.body).toMatchObject({
      from: String(end - 400 * day),
      to: String(end),
      context: [
        { kind: "datasource", id: "loki" },
        { kind: "query", from: String(end - 400 * day), to: String(end) },
      ],
    })
  })
})
