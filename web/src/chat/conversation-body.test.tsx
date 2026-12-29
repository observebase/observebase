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
import { observerActor, runQuestion } from "@/test/run-question"
import { request } from "@/test/thread-fixtures"
import { answeredWith, startedThread } from "@/test/started-threads"
import { editor, fakeApi, renderSignedIn, respond } from "@/test/signed-in"
import type { ObservebaseRequest } from "@/observebase/queries"

import { ChatPage } from "./chat-page"
import type { ChatMessage } from "./chat-messages"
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
    ui: <AgentChat agent={agent} about={[null, vi.fn()]} />,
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
  chatPatch: Partially<Chat> = {},
  routes: Record<string, unknown> = {}
) {
  const chat = fixture(componentSchemas.Chat, {
    id: "c1",
    title: place.subject.kind === "agent" ? "" : "Checkout",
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
    "GET /chats/c1/responder": fixture(componentSchemas.ChatResponder, {
      chat_id: "c1",
      read_only: false,
      responder:
        place.subject.kind === "agent"
          ? { kind: "custom", id: "a1", name: "Checkout watcher" }
          : null,
    }),
    "GET /chats/c1/messages": chatMessages([
      chatMessage(
        run === null
          ? {}
          : {
              kind:
                run.state === "failed" || run.state === "canceled"
                  ? "run"
                  : "message",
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
    ...routes,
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

  it("draws a thread under the agent's reply, and its actions only on hover", async () => {
    serve(
      place,
      null,
      {},
      {
        "GET /chats/c1/messages": chatMessages([
          chatMessage({
            id: "m2",
            body: "I'm starting a thread to check the errors.",
            actor: { ...observerActor, label: place.answeredBy },
            opens_thread: "m1",
          }),
          chatMessage({
            id: "m1",
            body: "What is going on?",
            threads: [
              startedThread({
                thread_id: "m1",
                parent_id: null,
                title: "Checkout errors since 14:00",
              }),
            ],
          }),
        ]),
      }
    )
    await renderSignedIn(place.ui)
    const line = await screen.findByRole("link", {
      name: "Open thread: Checkout errors since 14:00",
    })
    const reply = must(line.closest<HTMLElement>("article") ?? undefined)
    expect(
      await within(reply).findByText(
        "I'm starting a thread to check the errors."
      )
    ).toBeVisible()
    expect(reply).not.toHaveAttribute("data-own")
    expect(
      within(reply).getByRole("toolbar", { name: "Message actions" })
    ).not.toHaveClass("opacity-100")
  })

  it("draws an empty thread under the reply that opened it", async () => {
    serve(
      place,
      null,
      {},
      {
        "GET /chats/c1/messages": chatMessages([
          chatMessage({
            id: "m2",
            body: "I opened an empty thread.",
            actor: { ...observerActor, label: place.answeredBy },
            thread: {
              replies: 0,
              last_reply_at: null,
              resolved_at: null,
              digest: { v: 1, title: "Cart checks", root: "Answered." },
              queued_turn: null,
              question: null,
            },
          }),
          chatMessage({ id: "m1", body: "Create a new thread" }),
        ]),
      }
    )
    await renderSignedIn(place.ui)
    const line = await screen.findByRole("link", {
      name: "Open thread: Cart checks",
    })
    expect(line).toHaveTextContent("No messages yet")
    expect(line.closest("article")).toHaveTextContent(
      "I opened an empty thread."
    )
  })

  function asking(question = runQuestion(), after: ChatMessage[] = []) {
    const waits = question.state === "open"
    const state = waits ? "input_required" : "running"
    const run = runOf(place, { state, question })
    const ofRun = { id: "r1", kind: "ask", state }
    return [
      run,
      {
        "GET /chats/c1/messages": chatMessages(
          [
            chatMessage({ id: "m1", run: ofRun }),
            chatMessage({
              id: "m2",
              body: "Which one should I look into first?",
              actor: { ...observerActor, label: place.answeredBy },
              run: ofRun,
              question,
            }),
            ...after,
          ].reverse()
        ),
        "POST /chats/c1/messages": fixture(componentSchemas.ChatPosted, {
          chat_id: "c1",
          message_id: "m3",
          thread_id: null,
          to: "agent",
        }),
      },
    ] as const
  }

  it("shows only the question while the run waits for its answer", async () => {
    const [run, routes] = asking()
    serve(place, run, {}, routes)
    await renderSignedIn(place.ui)
    const card = await screen.findByRole("group", {
      name: `${place.answeredBy} asks Waiting on you`,
    })
    expect(card).toHaveTextContent("Which one should I look into first?")
    expect(screen.queryByText(/^Paused after/)).toBeNull()
    expect(screen.queryByText(/Reading checkout error logs/)).toBeNull()
  })

  it("takes a typed message as the answer, and says so", async () => {
    const [run, routes] = asking()
    const api = serve(place, run, {}, routes)
    const { user } = await renderSignedIn(place.ui)
    const box = await screen.findByPlaceholderText(
      "Choose above, or type your answer"
    )
    expect(
      screen.getByText(`Your reply answers ${place.answeredBy}'s question.`)
    ).toBeVisible()
    await user.type(box, "the cart{Enter}")
    await waitFor(() =>
      expect(api.sent("POST", "/chats/c1/messages")[0]?.body).toMatchObject({
        body: "the cart",
      })
    )
    expect(api.sent("POST", "/runs")).toHaveLength(0)
    expect(api.sent("PUT", "/chats/c1/queued-turn")).toHaveLength(0)
  })

  it("goes on under the message that answered", async () => {
    const [run, routes] = asking(
      runQuestion({ state: "answered", reply: "the cart" }),
      [chatMessage({ id: "m3", body: "the cart", run: null })]
    )
    serve(place, run, {}, routes)
    await renderSignedIn(place.ui)
    const live = await screen.findByText(/Reading checkout error logs/)
    const typed = must(document.querySelector("[data-request=m3]") ?? undefined)
    expect(
      typed.compareDocumentPosition(live) & Node.DOCUMENT_POSITION_FOLLOWING
    ).toBeTruthy()
    expect(
      screen.queryByPlaceholderText("Choose above, or type your answer")
    ).toBeNull()
  })

  it("shows the question of a thread under its line and leaves the box free", async () => {
    const question = runQuestion()
    const run = { id: "r1", state: "input_required", result_kind: "none" }
    const api = serve(
      place,
      null,
      {},
      {
        "GET /runs/r1": {
          request: runOf(place, { state: "input_required", question }),
        },
        "GET /chats/c1/messages": chatMessages([
          chatMessage({
            thread: fixture(componentSchemas.ChatMessageThread, {
              replies: 1,
              last_reply_at: null,
              resolved_at: null,
              queued_turn: null,
              question: {
                agent: { kind: "builtin", id: "o1", name: "Observer" },
                text: "Which one should I look into first?",
              },
              digest: fixture(componentSchemas.ThreadDigest, {
                v: 1,
                root: "Card gateway",
                run,
              }),
            }),
          }),
        ]),
      }
    )
    const { user } = await renderSignedIn(place.ui)
    expect(
      await screen.findByRole("group", {
        name: "Card gateway Waiting on you",
      })
    ).toBeVisible()
    expect(screen.queryByText(/Your reply answers/)).toBeNull()
    await user.type(
      await screen.findByRole("textbox", { name: /^(?!Type)/ }),
      "And the cart?{Enter}"
    )
    await waitFor(() => expect(api.sent("POST", "/runs")).toHaveLength(1))
    expect(api.sent("POST", "/chats/c1/messages")).toHaveLength(0)
  })

  function withThreads(
    messages: ChatMessage[],
    routes: Record<string, unknown> = {}
  ) {
    return serve(
      place,
      null,
      {},
      {
        "GET /chats/c1/messages": chatMessages(messages.toReversed()),
        "GET /runs/r8": {
          request: runOf(place, { id: "r8", state: "running" }),
        },
        "GET /runs/r9": {
          request: runOf(place, { id: "r9", state: "running" }),
        },
        ...routes,
      }
    )
  }
  const twoThreads = [
    startedThread(),
    startedThread({
      thread_id: "t2",
      run_id: "r9",
      title: "Slowest queries on orders",
    }),
  ]

  it("draws the threads an answer started, and stops one or all", async () => {
    const api = withThreads(answeredWith(twoThreads), {
      "POST /runs/r1/cancel": { request: runOf(place, { state: "canceled" }) },
      "POST /runs/r8/cancel": { request: runOf(place, { id: "r8" }) },
    })
    const { user } = await renderSignedIn(place.ui)
    const lines = within(await screen.findByRole("group", { name: "Threads" }))
    const line = lines.getByRole("link", {
      name: "Open thread: Compare p95 across 5 deploys",
    })
    expect(line).toHaveAccessibleDescription("Working")
    expect(must(line.getAttribute("href"))).toContain(
      place.replyHref.replace("m1", "t1")
    )
    expect(
      lines.getByRole("link", {
        name: "Open thread: Slowest queries on orders",
      })
    ).toBeVisible()

    line.focus()
    const about = within(
      await screen.findByRole("group", {
        name: "About Compare p95 across 5 deploys",
      })
    )
    await user.click(await about.findByRole("button", { name: /^Stop$/ }))
    await waitFor(() =>
      expect(api.sent("POST", "/runs/r8/cancel")).toHaveLength(1)
    )
    await user.click(about.getByRole("button", { name: "Stop all 2" }))
    await waitFor(() =>
      expect(api.sent("POST", "/runs/r1/cancel")).toHaveLength(1)
    )
  })

  it("asks the question of a started thread under its line", async () => {
    withThreads(answeredWith([startedThread({ state: "input_required" })]), {
      "GET /runs/r8": {
        request: runOf(place, {
          id: "r8",
          state: "input_required",
          question: runQuestion({ run_id: "r8" }),
        }),
      },
    })
    await renderSignedIn(place.ui)
    expect(
      await screen.findByRole("group", {
        name: "Compare p95 across 5 deploys Waiting on you",
      })
    ).toBeVisible()
    expect(
      screen.getByRole("link", { name: /^Open thread: Compare/ })
    ).toHaveAccessibleDescription("Waiting on you")
  })

  it("posts a thread's result under its title, and says when it failed", async () => {
    withThreads(
      answeredWith(
        [startedThread({ state: "failed" })],
        [
          chatMessage({
            id: "m3",
            kind: "run",
            body: "The **traces** were gone.",
            actor: observerActor,
            created_at: "2026-11-25T14:03:00Z",
            run: { id: "r8", kind: "investigate", state: "failed" },
            result: { thread_id: "t1", title: "Compare p95 across 5 deploys" },
          }),
        ]
      )
    )
    await renderSignedIn(place.ui)
    const result = must(
      (await screen.findByText("traces", { selector: "strong" })).closest(
        "article"
      ) ?? undefined
    )
    const title = within(result).getByRole("link", {
      name: "Open thread: Compare p95 across 5 deploys",
    })
    expect(must(title.getAttribute("href"))).toContain(
      place.replyHref.replace("m1", "t1")
    )
    expect(within(result).getByText("Failed")).toBeVisible()
  })

  it("shows in a thread's result what became of the changes it left unsaved", async () => {
    withThreads(
      answeredWith(
        [startedThread({ state: "succeeded" })],
        [
          chatMessage({
            id: "m3",
            kind: "run",
            body: "Changed, not saved: Added p99.",
            actor: observerActor,
            created_at: "2026-11-25T14:03:00Z",
            run: { id: "r8", kind: "investigate", state: "succeeded" },
            result: { thread_id: "t1", title: "Compare p95 across 5 deploys" },
          }),
        ]
      ),
      {
        "GET /runs/r8": {
          request: runOf(place, {
            id: "r8",
            state: "succeeded",
            status: "succeeded",
            result_kind: "draft",
            can_cancel: false,
            draft: {
              state: "carried",
              summary: "Added p99.",
              carried_to: "r9",
              version: null,
              proposal_id: null,
            },
          }),
        },
      }
    )
    await renderSignedIn(place.ui)
    expect(
      await screen.findByText("Changed, continued in a later step")
    ).toBeVisible()
    expect(screen.queryByText(/Added p99/)).toBeNull()
  })

  it("links an answer to the threads it used", async () => {
    const ended = twoThreads.map((thread) => ({
      ...thread,
      state: "succeeded",
    }))
    withThreads(answeredWith(ended), {
      "GET /runs/r1": {
        request: runOf(place, {
          state: "succeeded",
          status: "succeeded",
          result_kind: "answer",
          can_cancel: false,
          finding: fixture(componentSchemas.Finding, {
            title: "Checkout is slow",
            markdown: "Both point at the client timeout.",
            threads: ["t1", "t2"],
          }),
        }),
      },
    })
    const { user } = await renderSignedIn(place.ui)
    await user.click(await screen.findByRole("button", { name: "2 threads" }))
    const used = within(
      await screen.findByRole("dialog", { name: "Threads the answer used" })
    )
    expect(
      must(
        used
          .getByRole("link", { name: "Slowest queries on orders" })
          .getAttribute("href")
      )
    ).toContain(place.replyHref.replace("m1", "t2"))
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

  it("tries a stopped run again without leaving the place", async () => {
    const api = serve(
      place,
      runOf(place, {
        state: "canceled",
        status: "failed",
        can_cancel: false,
        finished_at: "2026-11-25T14:01:00Z",
        error: "the run was canceled",
        failure_code: "canceled",
        canceled_by: { kind: "user", id: editor.id, name: editor.name },
        allowed_actions: ["retry"],
      }),
      {},
      {
        "POST /runs/r1/retry": respond(202, {
          request: runOf(place, { id: "r2" }),
        }),
      }
    )
    const { user } = await renderSignedIn(place.ui)
    expect(await screen.findByText("You stopped this run.")).toBeVisible()
    expect(screen.queryByText("the run was canceled")).toBeNull()
    const read = api.sent("GET", "/chats/c1/messages").length
    await user.click(screen.getByRole("button", { name: "Try again" }))
    await waitFor(() =>
      expect(api.sent("POST", "/runs/r1/retry")).toHaveLength(1)
    )
    await waitFor(() =>
      expect(api.sent("GET", "/chats/c1/messages").length).toBeGreaterThan(read)
    )
  })
})

describe("An agent's own runs in the chat with it", () => {
  const place = must(places[2])
  const watcher = {
    ...chatMessage().actor,
    id: "a1",
    name: "Checkout watcher",
    label: "Checkout watcher",
    agent: { kind: "custom" as const, name: "Checkout watcher", client: null },
  }

  function wake(id: string, minute: number, title: string) {
    const runId = `run-${id}`
    return chatMessage({
      id,
      chat_id: "feed1",
      kind: "wake",
      body: "Every hour",
      actor: watcher,
      created_at: `2026-11-25T14:${String(minute).padStart(2, "0")}:00Z`,
      wake: {
        trigger_id: "t1",
        trigger_kind: "schedule",
        trigger_text: "Every hour",
        value: "",
      },
      automated: {
        trigger: "schedule",
        state: "succeeded",
        result_hidden: false,
      },
      run: { id: runId, kind: "investigate", state: "succeeded" },
      thread: {
        replies: 0,
        last_reply_at: null,
        resolved_at: null,
        queued_turn: null,
        question: null,
        digest: fixture(componentSchemas.ThreadDigest, {
          v: 1,
          root: "Every hour",
          run: { id: runId, state: "succeeded", result_kind: "answer" },
          answer: { title, leading_cause: "The deploy set a short timeout." },
        }),
      },
    })
  }

  function runThread(id: string, quiet: boolean) {
    return fixture(componentSchemas.CustomAgentRunThread, {
      kind: "thread",
      thread_id: id,
      root_kind: "wake",
      run: { id: `run-${id}`, state: "succeeded" },
      finding: { title: "Checked", no_incident: quiet },
      replies: 0,
      question: null,
    })
  }

  function serveRuns() {
    return serve(
      place,
      null,
      {},
      {
        "GET /chats/c1/messages": chatMessages([
          wake("w4", 40, "The deploy broke payments"),
          wake("w3", 30, "All fine again"),
          wake("w2", 20, "All fine"),
        ]),
        "GET /custom-agents/a1/threads": {
          threads: [
            runThread("w4", false),
            runThread("w3", true),
            runThread("w2", true),
          ],
          next_cursor: null,
        },
      }
    )
  }

  it("shows a run that still works as one reply above its thread", async () => {
    const working = {
      ...wake("w5", 50, ""),
      run: {
        id: "run-w5",
        kind: "investigate" as const,
        state: "running" as const,
      },
      automated: {
        trigger: "schedule" as const,
        state: "running" as const,
        result_hidden: false,
      },
      thread: null,
    }
    serve(
      place,
      null,
      {},
      {
        "GET /chats/c1/messages": chatMessages([working]),
        "GET /custom-agents/a1/threads": { threads: [], next_cursor: null },
        "GET /runs/run-w5": {
          request: request({ id: "run-w5", state: "running" }),
        },
      }
    )
    await renderSignedIn(place.ui)
    expect(
      await screen.findByRole("link", { name: /^Open thread:/ })
    ).toBeVisible()
    expect(screen.getByText(/working on this in a thread/)).toBeVisible()
    expect(screen.getAllByRole("article")).toHaveLength(1)
    expect(screen.queryByText("Running")).toBeNull()
  })

  it("shows a run under its trigger with its result, and folds the ones that found nothing new", async () => {
    serveRuns()
    const { user } = await renderSignedIn(place.ui)
    const fold = await screen.findByRole("button", {
      name: "2 scheduled runs found nothing new",
    })
    const rows = screen.getAllByRole("article")
    expect(rows).toHaveLength(1)
    expect(rows[0]).toHaveTextContent("Every hour")
    expect(rows[0]).toHaveTextContent("The deploy set a short timeout.")
    expect(
      screen.getByRole("link", {
        name: "Open thread: The deploy broke payments",
      })
    ).toHaveAttribute("href", "/agents/custom/a1?thread=w4&chat=feed1")
    expect(screen.queryByRole("link", { name: "Reply in thread" })).toBeNull()
    await user.click(fold)
    expect(screen.getAllByRole("article")).toHaveLength(3)
  })

  it("asks about a run in this chat with the run as context", async () => {
    const api = serveRuns()
    const { user } = await renderSignedIn(<ChatPage chatId="c1" />)
    await user.click(
      await screen.findByRole("button", { name: "Ask about this" })
    )
    const chips = await screen.findByRole("list", { name: "Context" })
    expect(chips).toHaveTextContent("The deploy broke payments")
    const box = screen.getByRole("textbox")
    expect(box).toHaveFocus()
    await user.type(box, "Is it over?{Enter}")
    await waitFor(() =>
      expect(api.sent("POST", "/runs")[0]?.body).toMatchObject({
        chat_id: "c1",
        prompt: "Is it over?",
        context: [{ kind: "run", id: "run-w4" }],
      })
    )
    await waitFor(() =>
      expect(
        screen.queryByText("The deploy broke payments", { selector: "li *" })
      ).toBeNull()
    )
  })
})
