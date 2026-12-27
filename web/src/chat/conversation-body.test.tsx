import type { ReactNode } from "react"
import { screen, waitFor, within } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { AgentChat } from "@/studio/agent-chat"
import { fixture, type Partially } from "@/test/api-fixtures"
import { chatMessage, chatMessages } from "@/test/chat-messages"
import { envelopeFixture } from "@/test/fake-server"
import { must } from "@/test/must"
import { pageOf } from "@/test/paged"
import { editor, fakeApi, renderSignedIn } from "@/test/signed-in"
import type { ObservebaseRequest } from "@/observebase/queries"

import { ChatPage } from "./chat-page"
import type { Chat } from "./chats-queries"
import { DashboardChat } from "./dashboard-chat"

const agent = fixture(componentSchemas.CustomAgent, {
  id: "a1",
  name: "Checkout watcher",
  chat_id: "feed1",
  state: "active",
  observation_id: null,
  allowed_actions: [],
  may_ask: true,
  runs: null,
})

type Place = {
  name: string
  ui: ReactNode
  subject: Chat["subject"]
  answeredBy: string
  replyHref: string
}

const places: Place[] = [
  {
    name: "Home",
    ui: <ChatPage chatId="c1" />,
    subject: { kind: "home", id: null },
    answeredBy: "Observer",
    replyHref: "/chats/c1/t/m1",
  },
  {
    name: "the dashboard panel",
    ui: (
      <DashboardChat
        dashboardId="d1"
        dashboardTitle="Checkout"
        chatId="c1"
        onOpenChat={vi.fn()}
      />
    ),
    subject: { kind: "dashboard", id: "d1" },
    answeredBy: "Observer",
    replyHref: "?tab=chat&chat=c1&open=m1",
  },
  {
    name: "the agent page",
    ui: <AgentChat agent={agent} />,
    subject: { kind: "agent", id: "a1" },
    answeredBy: "Checkout watcher",
    replyHref: "/agents/custom/a1?thread=m1&chat=c1",
  },
]

function runOf(
  place: Place,
  patch: Partially<ObservebaseRequest> = {}
): ObservebaseRequest {
  return fixture(componentSchemas.AgentRequest, {
    id: "r1",
    kind: "investigate",
    chat_id: "c1",
    prompt: "Why is checkout slow?",
    state: "running",
    status: "running",
    result_kind: "none",
    can_cancel: true,
    read_only: false,
    redacted: false,
    requested_by: { kind: "user", id: editor.id, name: editor.name },
    created_at: "2026-11-25T14:00:00Z",
    started_at: "2026-11-25T14:00:00Z",
    finished_at: null,
    steps: [
      fixture(componentSchemas.AgentStep, {
        message: "Reading checkout error logs",
      }),
    ],
    scope:
      place.subject.kind === "agent"
        ? { custom_agent: { id: "a1", name: "Checkout watcher" } }
        : null,
    ...patch,
  })
}

function serve(
  place: Place,
  run: ObservebaseRequest | null = null,
  chatPatch: Partially<Chat> = {}
) {
  const chat = fixture(componentSchemas.Chat, {
    id: "c1",
    title: place.subject.kind === "agent" ? "Checkout watcher" : "Checkout",
    visibility: "private",
    subject: place.subject,
    dashboard_id: place.subject.kind === "dashboard" ? "d1" : null,
    read_only: false,
    queued_turn: null,
    ...chatPatch,
  })
  return fakeApi({
    "GET /agent": fixture(componentSchemas.AgentInfo, { available: true }),
    "GET /datasources": pageOf("datasources", []),
    "GET /dashboards/d1": envelopeFixture(
      {
        specVersion: "0",
        title: "Checkout",
        time: { from: "now-1h", to: "now" },
        panels: [],
      },
      { id: "d1", role: "commenter" }
    ),
    "GET /chats": fixture(componentSchemas.ChatList, {
      chats: [chat],
      next_cursor: null,
      total_count: 1,
    }),
    "POST /chats": chat,
    "GET /chats/c1": { chat, turns: run === null ? [] : [run] },
    "GET /chats/c1/pins": { pins: [] },
    "GET /chats/c1/messages": chatMessages([
      chatMessage(
        run === null
          ? {}
          : {
              kind: run.state === "failed" ? "run" : "message",
              run: { id: run.id, kind: "ask", state: run.state },
            }
      ),
    ]),
    "GET /runs/r1": { request: run },
    "POST /runs/r1/cancel": { request: { ...run, state: "canceling" } },
    "POST /runs": Response.json(
      { request: runOf(place, { id: "r2", state: "queued" }) },
      { status: 202 }
    ),
  })
}

afterEach(() => {
  sessionStorage.clear()
  localStorage.clear()
})

describe.each(places)("The conversation on $name", (place) => {
  it("shows the live step under the name of who answers", async () => {
    serve(place, runOf(place))
    await renderSignedIn(place.ui)
    const answer = await screen.findByRole("article", {
      name: new RegExp(`^${place.answeredBy}, `),
    })
    expect(
      await within(answer).findByText(/Reading checkout error logs/)
    ).toBeVisible()
  })

  it("stops the run", async () => {
    const api = serve(place, runOf(place))
    const { user } = await renderSignedIn(place.ui)
    await user.click(await screen.findByRole("button", { name: /^Stop/ }))
    await waitFor(() =>
      expect(api.sent("POST", "/runs/r1/cancel")).toHaveLength(1)
    )
  })

  it("shows a second message that waits for the run", async () => {
    serve(place, runOf(place), {
      queued_turn: fixture(componentSchemas.QueuedTurn, {
        thread_id: null,
        prompt: "And the cart?",
        kind: "ask",
        state: "waiting",
        context: [],
      }),
    })
    await renderSignedIn(place.ui)
    const queued = await screen.findByRole("region", {
      name: "Queued message",
    })
    expect(queued).toHaveTextContent("And the cart?")
    expect(within(queued).getByRole("button", { name: "Remove" })).toBeVisible()
  })

  it("sends a message to this chat", async () => {
    const api = serve(place)
    const { user } = await renderSignedIn(place.ui)
    await screen.findByText("Why is checkout slow?")
    await user.type(await screen.findByRole("textbox"), "And the cart?{Enter}")
    await waitFor(() =>
      expect(api.sent("POST", "/runs")[0]?.body).toMatchObject({
        chat_id: "c1",
        prompt: "And the cart?",
      })
    )
  })

  it("opens a reply in a thread without leaving the place", async () => {
    serve(place)
    await renderSignedIn(place.ui)
    const reply = await screen.findByRole("link", { name: "Reply in thread" })
    expect(must(reply.getAttribute("href"))).toContain(place.replyHref)
  })

  it("says that a run failed", async () => {
    serve(
      place,
      runOf(place, {
        state: "failed",
        status: "failed",
        can_cancel: false,
        finished_at: "2026-11-25T14:01:00Z",
        error: "The model did not answer.",
      })
    )
    await renderSignedIn(place.ui)
    expect(await screen.findByText("The model did not answer.")).toBeVisible()
    expect(screen.queryByRole("button", { name: /^Stop/ })).toBeNull()
  })
})
