import { screen, waitFor, within } from "@testing-library/react"
import { toast } from "sonner"
import { act } from "react"
import { describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import type { Answer } from "@/answers/queries"
import type { ObservebaseRequest } from "@/observebase/queries"
import { fixture, type Partially } from "@/test/api-fixtures"
import { chatMessage, chatMessages } from "@/test/chat-messages"
import { pageOf } from "@/test/paged"
import { editor, fakeApi, problem, renderSignedIn } from "@/test/signed-in"

import { ChatPage } from "./chat-page"

const thumbs = encodeURIComponent("👍")
const check = encodeURIComponent("✅")

const agent = fixture(componentSchemas.AgentInfo, {
  available: true,
  model: "m1",
  effort: null,
})

function request(
  patch: Partially<ObservebaseRequest> = {}
): ObservebaseRequest {
  return fixture(componentSchemas.AgentRequest, {
    id: "r1",
    kind: "build",
    prompt: "Why is checkout slow?",
    investigation: false,
    chat_id: "c1",
    status: "succeeded",
    state: "succeeded",
    result_kind: "answer",
    dashboard_id: null,
    proposal_id: null,
    steps: [],
    usage: null,
    error: null,
    finding: null,
    read_only: false,
    redacted: false,
    requested_by: { kind: "user", id: editor.id, name: editor.name },
    started_at: "2026-11-25T14:00:00Z",
    finished_at: "2026-11-25T14:02:10Z",
    from: "2026-11-25T13:00:00Z",
    to: "2026-11-25T14:00:00Z",
    as_of: null,
    scope: null,
    ...patch,
  })
}

function answer(patch: Partially<Answer> = {}): Answer {
  return fixture(componentSchemas.Finding, {
    id: "f1",
    agent_request_id: "r1",
    observation_id: null,
    title: "Deploy raised latency",
    markdown: "The deploy raised latency.",
    evidence: [],
    from: "2026-11-25T13:00:00Z",
    to: "2026-11-25T14:00:00Z",
    as_of: null,
    suggested_change: null,
    ask_on: null,
    claims: [
      {
        text: "The deploy raised latency.",
        figures: [],
        evidence: [],
        inferred: true,
      },
    ],
    ...patch,
  })
}

function thread(patch: Record<string, unknown> = {}) {
  return {
    replies: 3,
    last_reply_at: new Date(Date.now() - 120_000).toISOString(),
    resolved_at: null,
    queued_turn: null,
    question: null,
    digest: fixture(componentSchemas.ThreadDigest, {
      v: 1,
      root: "Why is checkout slow?",
      run: { id: "r2", state: "succeeded", result_kind: "answer" },
      answer: { title: "Deploy raised latency" },
      participants: [
        {
          kind: "user",
          id: "u1",
          name: "Ada",
          agent_kind: null,
          client: null,
        },
        {
          kind: "agent",
          id: null,
          name: "Observer",
          agent_kind: "builtin",
          client: null,
        },
      ],
    }),
    ...patch,
  }
}

function queuedTurn(patch: Record<string, unknown> = {}) {
  return fixture(componentSchemas.QueuedTurn, {
    thread_id: null,
    prompt: "And the cart?",
    kind: "ask",
    state: "waiting",
    context: [],
    created_at: "2026-11-25T14:03:00Z",
    updated_at: "2026-11-25T14:03:00Z",
    ...patch,
  })
}

function serve(
  messages = [chatMessage()],
  extra: Record<string, unknown> = {},
  readOnly = false
) {
  return fakeApi({
    "GET /agent": agent,
    "GET /datasources": pageOf("datasources", []),
    "GET /chats/c1": fixture(componentSchemas.ChatDetail, { turns: [] }),
    "GET /chats/c1/pins": { pins: [] },
    "GET /chats/c1/messages": chatMessages(messages, { read_only: readOnly }),
    ...extra,
  })
}

describe("ChatPage", () => {
  it("lists the messages oldest first, naming others and not the viewer", async () => {
    const ben = chatMessage().actor
    serve([
      chatMessage({
        id: "m2",
        body: "And the cart?",
        created_at: "2026-11-25T14:05:00Z",
      }),
      chatMessage({
        id: "m1",
        body: "Why is checkout slow?",
        actor: { ...ben, id: "u2", name: "Ben", label: "Ben" },
      }),
    ])
    await renderSignedIn(<ChatPage chatId="c1" />)
    const list = await screen.findByRole("region", { name: "Conversation" })
    const rows = await within(list).findAllByRole("article")
    expect(rows).toHaveLength(2)
    expect(rows[0]).toHaveTextContent("Why is checkout slow?")
    expect(rows[1]).toHaveTextContent("And the cart?")
    expect(within(rows[0] as HTMLElement).getByText("Ben")).toBeVisible()
    expect(rows[1]).toHaveAccessibleName(/^You, /)
    expect(within(rows[1] as HTMLElement).queryByText("Ada")).toBeNull()
  })

  it("shows a thread as one line that opens the thread", async () => {
    serve([chatMessage({ id: "m1", thread: thread() })], {
      "GET /runs/r2": { request: request({ id: "r2" }) },
    })
    await renderSignedIn(<ChatPage chatId="c1" />)
    const card = await screen.findByRole("link", {
      name: "Open thread: Deploy raised latency",
    })
    expect(card).toHaveAttribute("href", "/chats/c1/t/m1")
    expect(card).toHaveAccessibleDescription("Done")
    expect(card).not.toHaveAttribute("aria-current")
    act(() => card.focus())
    expect(await screen.findByText("3 replies · last 2 min ago")).toBeVisible()
  })

  it("opens the thread of an automated run in the chat that holds it", async () => {
    serve([
      chatMessage({
        id: "m1",
        chat_id: "feed1",
        automated: {
          trigger: "schedule",
          state: "succeeded",
          result_hidden: false,
        },
        thread: thread(),
      }),
    ])
    await renderSignedIn(<ChatPage chatId="c1" />)
    expect(
      await screen.findByRole("link", {
        name: "Open thread: Deploy raised latency",
      })
    ).toHaveAttribute("href", "/chats/feed1/t/m1")
    expect(screen.queryByRole("link", { name: "Reply in thread" })).toBeNull()
  })

  it("shows only the trigger, time and state of a run whose result is hidden", async () => {
    serve([
      chatMessage({
        id: "m1",
        chat_id: "feed1",
        kind: "wake",
        body: "",
        actor: {
          ...chatMessage().actor,
          id: "a1",
          name: "Watcher",
          label: "Watcher",
        },
        automated: {
          trigger: "schedule",
          state: "failed",
          result_hidden: true,
        },
      }),
    ])
    await renderSignedIn(<ChatPage chatId="c1" />)
    const row = await screen.findByRole("article", { name: /^Watcher, / })
    expect(row).toHaveTextContent("Started on a schedule · Failed")
    expect(row).toHaveTextContent(
      "You can't see the result, because it is in an observation you can't open."
    )
    expect(row.querySelector("time")).toHaveAttribute(
      "datetime",
      "2026-11-25T14:00:00Z"
    )
    expect(within(row).queryByRole("link")).toBeNull()
    expect(within(row).queryByRole("button")).toBeNull()
  })

  it("offers the dashboard a build saved from its digest", async () => {
    serve([chatMessage({ id: "m1", thread: thread() })], {
      "GET /runs/r2": {
        request: request({
          id: "r2",
          result_kind: "version",
          result_version: 1,
          dashboard_id: "d9",
        }),
      },
    })
    await renderSignedIn(<ChatPage chatId="c1" />)
    const link = await screen.findByRole("link", { name: "Open dashboard" })
    expect(link).toHaveAttribute("href", "/d/d9")
  })

  it("offers no dashboard from a digest whose run saved none", async () => {
    serve([chatMessage({ id: "m1", thread: thread() })], {
      "GET /runs/r2": { request: request({ id: "r2" }) },
    })
    await renderSignedIn(<ChatPage chatId="c1" />)
    const line = await screen.findByRole("link", {
      name: "Open thread: Deploy raised latency",
    })
    act(() => line.focus())
    await screen.findByRole("group", { name: "About Deploy raised latency" })
    expect(screen.queryByRole("link", { name: "Open dashboard" })).toBeNull()
  })

  it("shows the live step of a running thread", async () => {
    const running = request({
      id: "r2",
      kind: "investigate",
      state: "running",
      status: "running",
      started_at: new Date(Date.now() - 60_000).toISOString(),
      finished_at: null,
      steps: [
        fixture(componentSchemas.AgentStep, { message: "Listed 37 metrics" }),
        fixture(componentSchemas.AgentStep, {
          message: "Reading cart traces from 13:30 to 14:00",
        }),
      ],
      usage: fixture(componentSchemas.AgentUsage, { call_limit: 12 }),
    })
    serve(
      [
        chatMessage({
          id: "m1",
          thread: thread({
            digest: fixture(componentSchemas.ThreadDigest, {
              v: 1,
              root: "Why is checkout slow?",
              run: { id: "r2", state: "running", result_kind: "none" },
            }),
          }),
        }),
      ],
      { "GET /runs/r2": { request: running } }
    )
    await renderSignedIn(<ChatPage chatId="c1" />)
    const card = await screen.findByRole("link", {
      name: "Open thread: Why is checkout slow?",
    })
    expect(card).toHaveAccessibleDescription("Working")
    act(() => card.focus())
    expect(
      await screen.findByText("Reading cart traces from 13:30 to 14:00")
    ).toBeVisible()
  })

  it("applies a proposal from its digest", async () => {
    const proposal = fixture(componentSchemas.Proposal, {
      id: "p1",
      state: "open",
      revision: 2,
      allowed_actions: ["merge"],
      mergeability: "current",
      target_version: 4,
      conflicts: [],
    })
    const api = serve(
      [
        chatMessage({
          id: "m1",
          thread: thread({
            digest: fixture(componentSchemas.ThreadDigest, {
              v: 1,
              root: "Add a panel",
              run: { id: "r2", state: "succeeded", result_kind: "proposal" },
              proposal: { title: "Add an errors panel" },
            }),
          }),
        }),
      ],
      {
        "GET /runs/r2": {
          request: request({
            id: "r2",
            kind: "build",
            result_kind: "proposal",
            proposal_id: "p1",
          }),
        },
        "GET /proposals/p1": proposal,
        "POST /proposals/p1/merge": fixture(componentSchemas.ProposalSummary, {
          id: "p1",
          dashboard_id: "d1",
          state: "merged",
          merged_version: 4,
        }),
      }
    )
    const { user } = await renderSignedIn(<ChatPage chatId="c1" />)
    await user.click(
      await screen.findByRole("button", { name: "Apply as version 4" })
    )
    await waitFor(() =>
      expect(api.sent("POST", "/proposals/p1/merge")[0]?.body).toMatchObject({
        revision: 2,
      })
    )
  })

  it("answers an Ask inline and moves on in a thread", async () => {
    serve(
      [
        chatMessage({
          id: "m2",
          kind: "run",
          body: "The deploy raised latency.",
          run: { id: "r1", kind: "ask", state: "succeeded" },
        }),
      ],
      {
        "GET /runs/r1": {
          request: request({
            finding: answer({
              evidence: [{ id: "evidence-1", title: "Latency" }],
            }),
          }),
        },
      }
    )
    const { user, router } = await renderSignedIn(<ChatPage chatId="c1" />, {
      url: "/chats/c1",
    })
    expect(await screen.findByText("The deploy raised latency.")).toBeVisible()
    expect(
      await screen.findByRole("button", { name: "Save to observation" })
    ).toBeVisible()
    await user.click(screen.getByRole("link", { name: "Reply in thread" }))
    await waitFor(() =>
      expect(router.state.location.pathname).toBe("/chats/c1/t/m2")
    )
  })

  it("saves an inline answer to an observation", async () => {
    const api = serve(
      [
        chatMessage({
          id: "m2",
          kind: "run",
          run: { id: "r1", kind: "ask", state: "succeeded" },
        }),
      ],
      {
        "GET /runs/r1": {
          request: request({
            finding: answer({
              evidence: [{ id: "evidence-1", title: "Latency" }],
            }),
          }),
        },
        "POST /runs/r1/observation": fixture(componentSchemas.AnswerSaved, {
          observation_id: "o1",
        }),
      }
    )
    const { user } = await renderSignedIn(<ChatPage chatId="c1" />)
    await user.click(
      await screen.findByRole("button", { name: "Save to observation" })
    )
    await waitFor(() =>
      expect(api.sent("POST", "/runs/r1/observation")).toHaveLength(1)
    )
  })

  it("says a message waits for an outside agent and cancels it", async () => {
    const waiting = request({
      id: "r3",
      state: "queued",
      status: "queued",
      finished_at: null,
      can_cancel: true,
      assigned_to: { kind: "mcp", id: "g1", name: "Claude Code" },
    })
    const api = serve(
      [
        chatMessage({
          id: "m3",
          run: { id: "r3", kind: "ask", state: "queued" },
        }),
      ],
      {
        "GET /runs/r3": { request: waiting },
        "POST /runs/r3/cancel": {
          request: { ...waiting, state: "canceling" },
        },
      }
    )
    const { user } = await renderSignedIn(<ChatPage chatId="c1" />)
    expect(
      await screen.findByText("Waiting for Claude Code to pick this up…")
    ).toBeVisible()
    await user.click(screen.getByRole("button", { name: "Cancel" }))
    await waitFor(() =>
      expect(api.sent("POST", "/runs/r3/cancel")).toHaveLength(1)
    )
  })

  it("offers a reply in a thread on each message", async () => {
    serve()
    await renderSignedIn(<ChatPage chatId="c1" />)
    expect(
      await screen.findByRole("link", { name: "Reply in thread" })
    ).toHaveAttribute("href", "/chats/c1/t/m1")
  })

  it("copies the text and the link of a message", async () => {
    serve()
    const { user } = await renderSignedIn(<ChatPage chatId="c1" />)
    await user.click(await screen.findByRole("button", { name: "Copy text" }))
    expect(await navigator.clipboard.readText()).toBe("Why is checkout slow?")
    await user.click(screen.getByRole("button", { name: "Copy link" }))
    expect(await navigator.clipboard.readText()).toBe(
      `${location.origin}/chats/c1?message=m1`
    )
  })

  it("says so when the text cannot be copied", async () => {
    serve()
    const { user } = await renderSignedIn(<ChatPage chatId="c1" />)
    const copy = await screen.findByRole("button", { name: "Copy text" })
    const stub = navigator.clipboard
    Object.defineProperty(navigator, "clipboard", {
      value: undefined,
      configurable: true,
    })
    const failed = vi.spyOn(toast, "error")
    await user.click(copy)
    await waitFor(() =>
      expect(failed).toHaveBeenCalledWith(
        "Could not copy. Select the text and press Ctrl+C or Cmd+C."
      )
    )
    failed.mockRestore()
    Object.defineProperty(navigator, "clipboard", {
      value: stub,
      configurable: true,
    })
  })

  it("toggles a reaction and says who reacted", async () => {
    let reactions = [
      {
        emoji: "👍",
        count: 1,
        mine: false,
        actors: [{ kind: "user" as const, id: "u2", name: "Grace" }],
      },
    ]
    const api = serve([], {
      "GET /chats/c1/messages": () =>
        chatMessages([chatMessage({ reactions })]),
      [`PUT /messages/m1/reactions/${thumbs}`]: () => {
        reactions = [
          {
            emoji: "👍",
            count: 2,
            mine: true,
            actors: [
              { kind: "user", id: "u2", name: "Grace" },
              { kind: "user", id: "u1", name: "Ada" },
            ],
          },
        ]
        return { message_id: "m1", reactions }
      },
      [`DELETE /messages/m1/reactions/${thumbs}`]: () => {
        reactions = [
          {
            emoji: "👍",
            count: 1,
            mine: false,
            actors: [{ kind: "user", id: "u2", name: "Grace" }],
          },
        ]
        return { message_id: "m1", reactions }
      },
    })
    const { user } = await renderSignedIn(<ChatPage chatId="c1" />)
    const chip = await screen.findByRole("button", {
      name: "1 reacted 👍, Grace",
    })
    expect(chip).toHaveAttribute("aria-pressed", "false")
    await user.click(chip)
    const mine = await screen.findByRole("button", {
      name: "2 reacted 👍, Grace, Ada",
    })
    expect(mine).toHaveAttribute("aria-pressed", "true")
    await user.click(mine)
    expect(
      await screen.findByRole("button", { name: "1 reacted 👍, Grace" })
    ).toHaveAttribute("aria-pressed", "false")
    expect(api.sent("PUT", `/messages/m1/reactions/${thumbs}`)).toHaveLength(1)
    expect(api.sent("DELETE", `/messages/m1/reactions/${thumbs}`)).toHaveLength(
      1
    )
  })

  it("shows a reaction at once and sends a second one while the first is in flight", async () => {
    const rocket = encodeURIComponent("🚀")
    let release: () => void = () => undefined
    const held = new Promise<void>((resolve) => {
      release = resolve
    })
    const api = serve([chatMessage()], {
      [`PUT /messages/m1/reactions/${thumbs}`]: async () => {
        await held
        return {
          message_id: "m1",
          reactions: [
            {
              emoji: "👍",
              count: 1,
              mine: true,
              actors: [{ kind: "user", id: "u1", name: "Ada" }],
            },
          ],
        }
      },
      [`PUT /messages/m1/reactions/${rocket}`]: {
        message_id: "m1",
        reactions: [
          {
            emoji: "🚀",
            count: 1,
            mine: true,
            actors: [{ kind: "user", id: "u1", name: "Ada" }],
          },
        ],
      },
    })
    const { user } = await renderSignedIn(<ChatPage chatId="c1" />)
    await user.click(await screen.findByRole("button", { name: "React" }))
    await user.click(
      await screen.findByRole("button", { name: "React with 👍" })
    )
    expect(
      await screen.findByRole("button", { name: "1 reacted 👍, Ada" })
    ).toHaveAttribute("aria-pressed", "true")
    await user.click(screen.getByRole("button", { name: "Add a reaction" }))
    await user.click(
      await screen.findByRole("button", { name: "React with 🚀" })
    )
    expect(
      await screen.findByRole("button", { name: "1 reacted 🚀, Ada" })
    ).toBeVisible()
    await waitFor(() =>
      expect(api.sent("PUT", `/messages/m1/reactions/${rocket}`)).toHaveLength(
        1
      )
    )
    release()
  })

  it("takes a reaction back when it cannot be saved", async () => {
    const api = serve([chatMessage()], {
      [`PUT /messages/m1/reactions/${thumbs}`]: problem(500, "internal"),
    })
    const { user } = await renderSignedIn(<ChatPage chatId="c1" />)
    await user.click(await screen.findByRole("button", { name: "React" }))
    await user.click(
      await screen.findByRole("button", { name: "React with 👍" })
    )
    await waitFor(() =>
      expect(api.sent("PUT", `/messages/m1/reactions/${thumbs}`)).toHaveLength(
        1
      )
    )
    await waitFor(() =>
      expect(
        screen.queryByRole("button", { name: "1 reacted 👍, Ada" })
      ).toBeNull()
    )
  })

  it("reacts with the check mark from the picker", async () => {
    const api = serve([chatMessage()], {
      [`PUT /messages/m1/reactions/${check}`]: {
        message_id: "m1",
        reactions: [{ emoji: "✅", count: 1, mine: true, actors: [] }],
      },
    })
    const { user } = await renderSignedIn(<ChatPage chatId="c1" />)
    await user.click(await screen.findByRole("button", { name: "React" }))
    await user.click(
      await screen.findByRole("button", { name: "React with ✅" })
    )
    await waitFor(() =>
      expect(api.sent("PUT", `/messages/m1/reactions/${check}`)).toHaveLength(1)
    )
  })

  it("shows no composer in a read-only chat", async () => {
    serve([chatMessage()], {}, true)
    await renderSignedIn(<ChatPage chatId="c1" />)
    expect(await screen.findByText("Why is checkout slow?")).toBeVisible()
    expect(
      screen.queryByRole("textbox", { name: "Message the agent" })
    ).toBeNull()
  })

  it("loads earlier messages on request", async () => {
    let calls = 0
    fakeApi({
      "GET /agent": agent,
      "GET /datasources": pageOf("datasources", []),
      "GET /chats/c1": fixture(componentSchemas.ChatDetail, { turns: [] }),
      "GET /chats/c1/pins": { pins: [] },
      "GET /chats/c1/messages": (sent: { search: URLSearchParams }) => {
        calls += 1
        return sent.search.get("cursor") === null
          ? chatMessages([chatMessage({ id: "m2", body: "Newer" })], {
              next_cursor: "older",
              total_count: 2,
            })
          : chatMessages([chatMessage({ id: "m1", body: "Older" })], {
              total_count: null,
            })
      },
    })
    const { user } = await renderSignedIn(<ChatPage chatId="c1" />)
    await user.click(
      await screen.findByRole("button", { name: "Earlier messages" })
    )
    const rows = await screen.findAllByRole("article")
    expect(rows[0]).toHaveTextContent("Older")
    expect(rows[1]).toHaveTextContent("Newer")
    expect(calls).toBeGreaterThanOrEqual(2)
  })

  it("shows the queued follow-up under the last message so it can be changed", async () => {
    serve([chatMessage()], {
      "GET /chats/c1": fixture(componentSchemas.ChatDetail, {
        chat: { id: "c1", queued_turn: queuedTurn() },
        turns: [],
      }),
    })
    await renderSignedIn(<ChatPage chatId="c1" />)
    const row = await screen.findByRole("region", {
      name: "Queued message",
    })
    expect(row).toHaveTextContent("And the cart?")
    expect(within(row).getByRole("button", { name: "Edit" })).toBeVisible()
    expect(within(row).getByRole("button", { name: "Remove" })).toBeVisible()
  })

  it("puts a sent message back in the box to edit and send again", async () => {
    serve([chatMessage()])
    const { user } = await renderSignedIn(<ChatPage chatId="c1" />)
    await user.click(
      await screen.findByRole("button", { name: "Edit and send again" })
    )
    const box = screen.getByRole("textbox", { name: "Message the agent" })
    expect(box).toHaveValue("Why is checkout slow?")
    expect(box).toHaveFocus()
  })

  it("leaves a follow-up queued in a thread to its thread", async () => {
    serve([chatMessage()], {
      "GET /chats/c1": fixture(componentSchemas.ChatDetail, {
        chat: {
          id: "c1",
          queued_turn: queuedTurn({ thread_id: "m1" }),
        },
        turns: [],
      }),
    })
    await renderSignedIn(<ChatPage chatId="c1" />)
    expect(await screen.findByText("Why is checkout slow?")).toBeVisible()
    expect(screen.queryByRole("region", { name: "Queued message" })).toBeNull()
  })

  it("shows a queued follow-up once it starts, without a reload", async () => {
    vi.useFakeTimers({ shouldAdvanceTime: true })
    try {
      let started = false
      fakeApi({
        "GET /agent": agent,
        "GET /datasources": pageOf("datasources", []),
        "GET /chats/c1/pins": { pins: [] },
        "GET /chats/c1": () =>
          fixture(componentSchemas.ChatDetail, {
            chat: {
              id: "c1",
              queued_turn: started ? null : queuedTurn(),
              last_turn: {
                id: started ? "r2" : "r1",
                state: started ? "running" : "succeeded",
              },
            },
            turns: [],
          }),
        "GET /chats/c1/messages": () =>
          chatMessages(
            started
              ? [
                  chatMessage({
                    id: "m2",
                    body: "And the cart?",
                    created_at: "2026-11-25T14:05:00Z",
                  }),
                  chatMessage(),
                ]
              : [chatMessage()]
          ),
      })
      await renderSignedIn(<ChatPage chatId="c1" />)
      expect(await screen.findByText("Why is checkout slow?")).toBeVisible()
      started = true
      await act(() => vi.advanceTimersByTimeAsync(5000))
      await act(() => vi.advanceTimersByTimeAsync(5000))
      const list = screen.getByRole("region", { name: "Conversation" })
      await waitFor(() =>
        expect(within(list).getAllByRole("article")).toHaveLength(2)
      )
    } finally {
      vi.useRealTimers()
    }
  })

  it("says when the chat is not there and links back to chats", async () => {
    fakeApi({
      "GET /agent": agent,
      "GET /datasources": pageOf("datasources", []),
      "GET /chats/c1": problem(404, "not_found"),
      "GET /chats/c1/messages": problem(404, "not_found"),
    })
    await renderSignedIn(<ChatPage chatId="c1" />)
    expect(await screen.findByText("Chat not found")).toBeVisible()
    expect(
      screen.getByText("It does not exist, or you cannot see it.")
    ).toBeVisible()
    expect(screen.getByRole("link", { name: "Back to chats" })).toHaveAttribute(
      "href",
      "/chats"
    )
    expect(screen.queryByRole("button", { name: "Retry" })).toBeNull()
  })

  it("writes a comment on the subject from a shared chat, with no model picker", async () => {
    const api = serve([chatMessage()], {
      "GET /chats/c1": problem(404, "not_found"),
      "GET /mentionables": { users: [], agents: [] },
      "GET /agents": fixture(componentSchemas.AgentsOverview, {
        default_agent_id: "o1",
        agents: [
          fixture(componentSchemas.AgentListItem, {
            id: "o1",
            kind: "builtin",
            name: "Observer",
          }),
        ],
      }),
      "GET /agents/connected": pageOf("connected", []),
      "GET /agents/service-accounts": pageOf("service_accounts", []),
      "GET /threads": fixture(componentSchemas.ThreadPage, {
        threads: [
          fixture(componentSchemas.Thread, {
            id: "t1",
            target: { kind: "dashboard", id: "d1" },
          }),
        ],
        messages: [],
        next_cursor: null,
        can_comment: true,
      }),
      "POST /threads": fixture(componentSchemas.ThreadSent, {
        thread: { id: "t9" },
        to: "everyone",
        replayed: false,
      }),
    })
    const { user } = await renderSignedIn(<ChatPage chatId="c1" />)
    const box = await screen.findByRole("textbox", { name: "Write a comment" })
    expect(
      await screen.findByRole("checkbox", { name: "Send to Observer" })
    ).not.toBeChecked()
    expect(screen.queryByRole("button", { name: /^Model:/ })).toBeNull()
    expect(api.sent("GET", "/threads")[0]?.search.get("chat_id")).toBe("c1")
    await user.type(box, "Rolled back{Enter}")
    await waitFor(() => expect(api.sent("POST", "/threads")).toHaveLength(1))
    expect(api.sent("POST", "/threads")[0]?.body).toMatchObject({
      target: "dashboard:d1",
      body: "Rolled back",
    })
    expect(api.sent("POST", "/chats/c1/messages")).toHaveLength(0)
  })

  it("offers Retry when the chat could not be loaded for another reason", async () => {
    fakeApi({
      "GET /agent": agent,
      "GET /datasources": pageOf("datasources", []),
      "GET /chats/c1": problem(500, "internal"),
      "GET /chats/c1/messages": problem(500, "internal"),
    })
    await renderSignedIn(<ChatPage chatId="c1" />)
    expect(await screen.findByText("Could not load this chat")).toBeVisible()
    expect(screen.getByRole("button", { name: "Retry" })).toBeVisible()
  })
})

describe("following a build from its chat", () => {
  async function ask(patches: Partially<ObservebaseRequest>[]) {
    let reads = 0
    const waiting = chatMessage({
      run: { id: "r1", state: "running" },
    })
    serve([waiting], {
      "GET /runs/r1": () => {
        const patch = patches[Math.min(reads, patches.length - 1)]
        reads += 1
        return {
          request: request({
            intent: "ask",
            base_version: null,
            comment_id: null,
            build: null,
            result_kind: "none",
            ...patch,
          }),
        }
      },
    })
    const { router } = await renderSignedIn(<ChatPage chatId="c1" />)
    return { router, reads: () => reads }
  }

  const working = { status: "running", state: "running" } as const
  const build = { saves: 1, panels: 1, planned_panels: 4 }

  it("opens the live build when the first panel is saved", async () => {
    const { router } = await ask([working, { ...working, build }])
    await waitFor(() => expect(router.state.location.pathname).toBe("/b/r1"), {
      timeout: 5000,
    })
  })

  it("opens the dashboard with the chat beside it when the build ends between two reads", async () => {
    const { router } = await ask([
      working,
      { result_kind: "version", result_version: 1, dashboard_id: "d1" },
    ])
    await waitFor(() => expect(router.state.location.pathname).toBe("/d/d1"), {
      timeout: 5000,
    })
    expect(router.state.location.search).toEqual({ tab: "chat", chat: "c1" })
  })

  it("stays on a chat opened while the build was already on its way", async () => {
    const { router, reads } = await ask([{ ...working, build }])
    const start = router.state.location.pathname
    await waitFor(() => expect(reads()).toBeGreaterThan(1), { timeout: 5000 })
    expect(router.state.location.pathname).toBe(start)
  })
})
