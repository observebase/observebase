import { screen, waitFor, within } from "@testing-library/react"
import { describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import type { Answer } from "@/answers/queries"
import type { ObservebaseRequest } from "@/observebase/queries"
import { fixture, type Partially } from "@/test/api-fixtures"
import {
  editor,
  fakeApi,
  problem,
  renderSignedIn,
  type SentRequest,
} from "@/test/signed-in"

import type { Chat } from "./chats-queries"
import { Conversation } from "./conversation"
import { pageOf } from "@/test/paged"

vi.mock("@/lib/scoped-storage", () => ({
  scopedKey: (base: string) => `${base}:u1`,
}))

const at = (minute: number) =>
  `2026-11-25T14:${String(minute).padStart(2, "0")}:00Z`

function run(patch: Partially<ObservebaseRequest> = {}): ObservebaseRequest {
  return fixture(componentSchemas.AgentRequest, {
    id: "r1",
    kind: "build",
    title: "Checkout",
    prompt: "Why is checkout slow?",
    intent: "ask",
    investigation: false,
    base_version: null,
    comment_id: null,
    panel_id: null,
    dashboard_id: null,
    chat_id: "c1",
    status: "succeeded",
    state: "succeeded",
    result_kind: "answer",
    result_version: null,
    allowed_actions: [],
    build: null,
    build_saved_at: null,
    steps: [],
    live_text: null,
    usage: null,
    error: null,
    failure_code: null,
    continues_id: null,
    continued_by: null,
    retried_by: null,
    continue_note: null,
    proposal_id: null,
    queue_position: null,
    can_cancel: false,
    read_only: false,
    redacted: false,
    finding: null,
    settled: null,
    subject_observation_id: null,
    conclude_requested_at: null,
    requested_by: { kind: "user", id: editor.id, name: editor.name },
    created_at: at(0),
    started_at: at(0),
    finished_at: at(1),
    from: at(0),
    to: at(1),
    as_of: null,
    scope: null,
    rerun_of: null,
    versions: [],
    ...patch,
  })
}

function finding(id: string, text: string): Answer {
  return fixture(componentSchemas.Finding, {
    id,
    agent_request_id: id,
    observation_id: null,
    title: text,
    markdown: text,
    from: at(0),
    to: at(1),
    suggested_change: null,
    ask_on: null,
    claims: [{ text, figures: [], evidence: [], inferred: true }],
  })
}

const turns = [
  run({
    id: "r1",
    prompt: "First question",
    created_at: at(0),
    finding: finding("r1", "First answer"),
  }),
  run({
    id: "r2",
    prompt: "Second question",
    created_at: at(2),
    finding: finding("r2", "Second answer"),
  }),
  run({
    id: "r3",
    prompt: "Third question",
    created_at: at(4),
    finding: finding("r3", "Third answer"),
  }),
]

function chatOf(patch: Partially<Chat> = {}) {
  return fixture(componentSchemas.ChatDetail, {
    chat: fixture(componentSchemas.Chat, {
      id: "c1",
      title: "Checkout questions",
      dashboard_id: null,
      dashboard_title: null,
      observation_id: null,
      read_only: false,
      scope: null,
      queued_turn: null,
      last_turn: null,
      ...patch,
    }),
    turns,
  })
}

const agent = fixture(componentSchemas.AgentInfo, {
  available: true,
  model: "m1",
  effort: null,
})

function routes(extra: Record<string, unknown> = {}) {
  return {
    "GET /agent": agent,
    "GET /datasources": pageOf("datasources", []),
    "GET /chats/c1": chatOf(),
    ...Object.fromEntries(
      turns.map((turn) => [`GET /runs/${turn.id}`, { request: turn }])
    ),
    ...extra,
  }
}

describe("Conversation", () => {
  it("reads a chat from its own runs and folds the older turns", async () => {
    const api = fakeApi(routes())
    const { user } = await renderSignedIn(<Conversation requestId="r3" />, {
      url: "/c/r3",
    })

    const transcript = await screen.findByRole("region", {
      name: "Conversation",
    })
    expect(await within(transcript).findByText("Third answer")).toBeVisible()
    const folded = within(transcript).getByRole("region", {
      name: "Run: First question",
    })
    expect(
      within(transcript).getByRole("region", { name: "Run: Second question" })
    ).toBeVisible()

    await user.click(within(folded).getByRole("button", { name: "Expand run" }))
    expect(await within(transcript).findByText("First answer")).toBeVisible()
    expect(
      api.requests.every((request) => !request.path.startsWith("/observations"))
    ).toBe(true)
  })

  it("reads the turns that the newest ones leave out", async () => {
    const chat = chatOf({ turns: 3 })
    const api = fakeApi(
      routes({
        "GET /chats/c1": (request: SentRequest) =>
          request.search.has("limit")
            ? { ...chat, turns: turns.slice(1) }
            : chat,
      })
    )
    await renderSignedIn(<Conversation requestId="r3" />, { url: "/c/r3" })
    const transcript = await screen.findByRole("region", {
      name: "Conversation",
    })
    expect(
      await within(transcript).findByRole("region", {
        name: "Run: First question",
      })
    ).toBeVisible()
    expect(within(transcript).getByText("Third answer")).toBeVisible()
    expect(
      api.sent("GET", "/chats/c1").map((sent) => sent.search.get("limit"))
    ).toEqual(["50", null])
  })

  it("offers to retry when the older turns cannot be read", async () => {
    let refuses = true
    const chat = chatOf({ turns: 3 })
    fakeApi(
      routes({
        "GET /chats/c1": (request: SentRequest) => {
          if (request.search.has("limit"))
            return { ...chat, turns: turns.slice(1) }
          return refuses ? problem(400, "invalid") : chat
        },
      })
    )
    const { user } = await renderSignedIn(<Conversation requestId="r3" />, {
      url: "/c/r3",
    })
    expect(await screen.findByText(/earlier messages/)).toBeVisible()
    expect(await screen.findByText("Third answer")).toBeVisible()
    refuses = false
    await user.click(screen.getByRole("button", { name: "Retry" }))
    expect(
      await screen.findByRole("region", { name: "Run: First question" })
    ).toBeVisible()
    expect(screen.queryByText(/earlier messages/)).toBeNull()
  })

  it("sends a follow-up into the same chat", async () => {
    const next = run({
      id: "r4",
      prompt: "Fourth question",
      status: "queued",
      state: "queued",
      created_at: at(6),
      finished_at: null,
      started_at: null,
    })
    const api = fakeApi(
      routes({
        "POST /runs": { request: next },
        "GET /runs/r4": { request: next },
      })
    )
    const { user } = await renderSignedIn(<Conversation requestId="r3" />, {
      url: "/c/r3",
    })
    const field = await screen.findByRole("textbox", {
      name: "Message the agent",
    })
    expect(field).toHaveAttribute(
      "placeholder",
      "Ask about your services, or describe what you need"
    )
    await user.type(field, "Fourth question{Enter}")
    expect(await screen.findByText("Fourth question")).toBeInTheDocument()
    expect(api.sent("POST", "/runs")[0]?.body).toMatchObject({
      prompt: "Fourth question",
      chat_id: "c1",
    })
  })

  it("edits and removes a queued follow-up", async () => {
    const queued = fixture(componentSchemas.QueuedTurn, {
      prompt: "Then check payments",
      kind: "ask",
      state: "waiting",
    })
    const running = run({
      ...turns[2],
      status: "running",
      state: "running",
      finished_at: null,
      can_cancel: true,
    })
    const api = fakeApi(
      routes({
        "GET /chats/c1": {
          ...chatOf({ queued_turn: queued }),
          turns: [...turns.slice(0, 2), running],
        },
        "GET /runs/r3": { request: running },
        "PUT /chats/c1/queued-turn": fixture(componentSchemas.Chat, {
          id: "c1",
          queued_turn: queued,
        }),
        "DELETE /chats/c1/queued-turn": problem(409, "queued_turn_starting"),
      })
    )
    const { user } = await renderSignedIn(<Conversation requestId="r3" />, {
      url: "/c/r3",
    })
    const row = await screen.findByRole("region", { name: "Queued message" })
    expect(within(row).getByText("Then check payments")).toBeVisible()
    expect(
      screen.getByRole("textbox", { name: "Message the agent" })
    ).toHaveAttribute("placeholder", "Add to the queued message")

    await user.click(within(row).getByRole("button", { name: "Edit" }))
    const field = within(row).getByRole("textbox", { name: "Queued follow-up" })
    await user.clear(field)
    await user.click(within(row).getByRole("button", { name: /Save/ }))
    expect(
      within(row).getByText("Write the follow-up, or remove it.")
    ).toBeVisible()
    await user.type(field, "Check payments too")
    await user.click(within(row).getByRole("button", { name: /Save/ }))
    await waitFor(() =>
      expect(api.sent("PUT", "/chats/c1/queued-turn")[0]?.body).toEqual({
        prompt: "Check payments too",
        kind: "ask",
      })
    )

    await user.click(await within(row).findByRole("button", { name: "Remove" }))
    expect(
      await within(row).findByText(
        "The queued follow-up is already starting, so it can no longer change."
      )
    ).toBeVisible()
  })

  it("sends a queued follow-up's references again when its text is edited", async () => {
    const queued = fixture(componentSchemas.QueuedTurn, {
      prompt: "Then check payments",
      kind: "ask",
      state: "waiting",
      context: [
        {
          kind: "service",
          id: "payments",
          parent_id: "tempo",
          name: "payments",
          from: null,
          to: null,
        },
      ],
    })
    const running = run({
      ...turns[2],
      status: "running",
      state: "running",
      finished_at: null,
      can_cancel: true,
    })
    const api = fakeApi(
      routes({
        "GET /chats/c1": {
          ...chatOf({ queued_turn: queued }),
          turns: [...turns.slice(0, 2), running],
        },
        "GET /runs/r3": { request: running },
        "PUT /chats/c1/queued-turn": fixture(componentSchemas.Chat, {
          id: "c1",
          queued_turn: queued,
        }),
      })
    )
    const { user } = await renderSignedIn(<Conversation requestId="r3" />, {
      url: "/c/r3",
    })
    const row = await screen.findByRole("region", { name: "Queued message" })
    await user.click(within(row).getByRole("button", { name: "Edit" }))
    const field = within(row).getByRole("textbox", { name: "Queued follow-up" })
    await user.clear(field)
    await user.type(field, "Check payments too")
    await user.click(within(row).getByRole("button", { name: /Save/ }))
    await waitFor(() =>
      expect(api.sent("PUT", "/chats/c1/queued-turn")[0]?.body).toEqual({
        prompt: "Check payments too",
        kind: "ask",
        context: [{ kind: "service", id: "payments", parent_id: "tempo" }],
      })
    )
  })

  it("shows no composer in a read-only chat", async () => {
    const readOnly = run({ ...turns[2], read_only: true })
    fakeApi(routes({ "GET /runs/r3": { request: readOnly } }))
    await renderSignedIn(<Conversation requestId="r3" />, {
      url: "/c/r3",
    })
    expect(await screen.findByText("Third answer")).toBeVisible()
    expect(
      screen.queryByRole("textbox", { name: "Message the agent" })
    ).toBeNull()
  })

  it("explains a chat the viewer cannot open", async () => {
    fakeApi({ "GET /runs/r3": problem(404, "not_found") })
    await renderSignedIn(<Conversation requestId="r3" />, { url: "/c/r3" })
    expect(await screen.findByRole("alert")).toHaveTextContent(
      /can't open this chat/
    )
  })

  it("retries a request that could not load", async () => {
    let calls = 0
    fakeApi(
      routes({
        "GET /runs/r3": () =>
          ++calls === 1
            ? problem(500, "internal", "server fell over")
            : { request: turns[2] },
      })
    )
    const { user } = await renderSignedIn(<Conversation requestId="r3" />, {
      url: "/c/r3",
    })
    expect(await screen.findByText("Could not load this request")).toBeVisible()
    expect(screen.getByText("Server fell over.")).toBeVisible()
    await user.click(screen.getByRole("button", { name: "Retry" }))
    expect(await screen.findByText("Third answer")).toBeVisible()
  })

  it("retries a chat that could not load", async () => {
    let calls = 0
    fakeApi(
      routes({
        "GET /chats/c1": () =>
          ++calls === 1 ? problem(500, "internal", "no chat") : chatOf(),
      })
    )
    const { user } = await renderSignedIn(<Conversation requestId="r3" />, {
      url: "/c/r3",
    })
    expect(await screen.findByText("No chat.")).toBeVisible()
    await user.click(screen.getByRole("button", { name: "Retry" }))
    expect(await screen.findByText("Third answer")).toBeVisible()
  })

  it("links a pane to the chat page by the chat's id", async () => {
    fakeApi(routes())
    await renderSignedIn(<Conversation requestId="r3" />, { url: "/d/d1" })
    expect(
      await screen.findByRole("link", { name: "Open the chat page" })
    ).toHaveAttribute("href", "/chats/c1")
  })

  it("shows a chat in a pane with a link to its page", async () => {
    const only = run({
      id: "r9",
      chat_id: null,
      finding: finding("r9", "Only answer"),
    })
    fakeApi({ "GET /agent": agent, "GET /runs/r9": { request: only } })
    await renderSignedIn(<Conversation requestId="r9" />, {
      url: "/d/d1",
    })
    expect(
      await screen.findByRole("link", { name: "Open the chat page" })
    ).toHaveAttribute("href", "/c/r9")
    expect(await screen.findByText("Only answer")).toBeVisible()
  })

  it("names the dashboard a chat is about", async () => {
    fakeApi(
      routes({
        "GET /chats/c1": chatOf({
          dashboard_id: "d1",
          dashboard_title: "Checkout",
        }),
        "GET /dashboards/d1": fixture(componentSchemas.DashboardWithVersion, {
          dashboard: { id: "d1", title: "Checkout board" },
        }),
      })
    )
    await renderSignedIn(<Conversation requestId="r3" />, {
      url: "/c/r3",
    })
    expect(
      await screen.findByRole("textbox", { name: "Message the agent" })
    ).toHaveAttribute(
      "placeholder",
      "Ask about this dashboard, or describe a change"
    )
  })
})
