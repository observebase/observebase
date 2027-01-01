import { screen, waitFor, within } from "@testing-library/react"
import { afterEach, describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import type { ObservebaseRequest } from "@/observebase/queries"
import { fixture, type Partially } from "@/test/api-fixtures"
import { chatMessage, chatMessages } from "@/test/chat-messages"
import {
  editor,
  fakeApi,
  problem,
  renderSignedIn,
  respond,
} from "@/test/signed-in"

import { ChatPane } from "./chat-pane"
import type { ChatMessage } from "./chat-messages"
import type { Chat } from "./chats-queries"

const prompt = "Build a checkout dashboard"

function run(patch: Partially<ObservebaseRequest> = {}): ObservebaseRequest {
  return fixture(componentSchemas.AgentRequest, {
    id: "r1",
    chat_id: "c1",
    kind: "build",
    intent: "ask",
    prompt,
    state: "running",
    status: "running",
    result_kind: "none",
    result_version: null,
    requested_by: { kind: "user", id: editor.id, name: editor.name },
    dashboard_id: null,
    build: null,
    finding: null,
    error: null,
    failure_code: null,
    read_only: false,
    redacted: false,
    can_cancel: true,
    created_at: "2026-11-25T14:00:00Z",
    started_at: "2026-11-25T14:00:00Z",
    finished_at: null,
    ...patch,
  })
}

const ended = {
  can_cancel: false,
  finished_at: "2026-11-25T14:01:00Z",
}

function asked(request: ObservebaseRequest): ChatMessage {
  const answered = request.status === "succeeded" || request.status === "failed"
  return chatMessage({
    id: `m-${request.id}`,
    kind: answered ? "run" : "message",
    body: answered ? "" : request.prompt,
    run: { id: request.id, kind: "build", state: request.state },
  })
}

function serve(
  request: ObservebaseRequest,
  {
    chat = {},
    routes = {},
  }: { chat?: Partially<Chat>; routes?: Record<string, unknown> } = {}
) {
  return fakeApi({
    "GET /agent": fixture(componentSchemas.AgentInfo, { available: true }),
    "GET /runs/r1": { request },
    "GET /chats/c1": fixture(componentSchemas.ChatDetail, {
      chat: { id: "c1", visibility: "private", queued_turn: null, ...chat },
      turns: [request],
    }),
    "GET /chats/c1/messages": chatMessages([
      chatMessage({ id: "m0", body: prompt }),
      asked(request),
    ]),
    ...routes,
  })
}

function pane(request: ObservebaseRequest) {
  return <ChatPane request={request} chatId="c1" />
}

afterEach(() => {
  sessionStorage.clear()
})

describe("ChatPane", () => {
  it("keeps the chat as it was while the dashboard is built beside it", async () => {
    const request = run({
      steps: [
        fixture(componentSchemas.AgentStep, {
          status: "ok",
          message: "Saved panel 1 of 3: Request rate",
        }),
      ],
    })
    serve(request, {
      routes: { "GET /chats/c1/messages": chatMessages([asked(request)]) },
    })
    await renderSignedIn(pane(request))
    const chat = await screen.findByRole("region", { name: "Conversation" })
    expect(await within(chat).findByText(prompt)).toBeVisible()
    expect(
      await within(chat).findByText("Saved panel 1 of 3: Request rate")
    ).toBeVisible()
    expect(
      await screen.findByRole("button", { name: "Stop the run" })
    ).toBeVisible()
    expect(screen.getAllByRole("button", { name: /^Stop/ })).toHaveLength(1)
  })

  it("shows the answer of a finished run as a message in the chat", async () => {
    const request = run({
      ...ended,
      state: "succeeded",
      status: "succeeded",
      result_kind: "answer",
      finding: fixture(componentSchemas.Finding, {
        id: "f1",
        observation_id: null,
        markdown: "Checkout has three panels",
        claims: [],
      }),
    })
    serve(request)
    await renderSignedIn(pane(request))
    const chat = await screen.findByRole("region", { name: "Conversation" })
    expect(
      await within(chat).findByText("Checkout has three panels")
    ).toBeVisible()
    expect(within(chat).getByText(prompt)).toBeVisible()
    expect(
      screen.getByRole("textbox", { name: "Message the agent" })
    ).toBeVisible()
    expect(screen.queryByRole("button", { name: /^Stop/ })).toBeNull()
  })

  it("shows what went wrong and a way on when the build fails", async () => {
    const request = run({
      ...ended,
      state: "failed",
      status: "failed",
      error: "the model did not answer",
    })
    serve(request)
    await renderSignedIn(pane(request))
    const chat = await screen.findByRole("region", { name: "Conversation" })
    expect(await within(chat).findByText(/model did not answer/i)).toBeVisible()
    expect(
      screen.getByRole("link", { name: "Open the chat page" })
    ).toHaveAttribute("href", "/chats/c1")
  })

  it("opens the build of a run tried again once it has a panel", async () => {
    const failed = run({
      ...ended,
      state: "failed",
      status: "failed",
      error: "the model did not answer",
      allowed_actions: ["retry"],
    })
    let again = run({ id: "r2" })
    let retried = false
    serve(failed, {
      routes: {
        "GET /runs/r2": () => ({ request: again }),
        "POST /runs/r1/retry": () => {
          retried = true
          return respond(202, { request: again })
        },
        "GET /chats/c1/messages": () =>
          chatMessages(
            retried ? [asked(again), asked(failed)] : [asked(failed)]
          ),
      },
    })
    const { user, router, queryClient } = await renderSignedIn(pane(failed), {
      url: "/b/r1",
    })
    await user.click(await screen.findByRole("button", { name: "Try again" }))
    const answer = await screen.findByRole("article", { name: /^Observer,/ })
    expect(within(answer).getByRole("button", { name: /^Stop/ })).toBeVisible()
    expect(router.state.location.pathname).toBe("/b/r1")
    again = run({
      id: "r2",
      build: { saves: 1, panels: 1, planned_panels: 3, title: "Checkout" },
    })
    await queryClient.invalidateQueries()
    await waitFor(() => expect(router.state.location.pathname).toBe("/b/r2"))
  })

  it("shows the call that the run asked to have approved", async () => {
    const request = run({
      ...ended,
      state: "succeeded",
      status: "succeeded",
      steps: [
        fixture(componentSchemas.AgentStep, {
          status: "ok",
          tool: "propose_action",
          message: "Asked for approval",
        }),
      ],
    })
    serve(request, {
      routes: {
        "GET /action-requests": {
          action_requests: [
            fixture(componentSchemas.ActionRequest, {
              id: "0a1b2c3d-0000-4000-8000-0000000000a1",
              state: "waiting",
              tool: "restart_pod",
              source: {
                uid: "ops",
                name: "Cluster tools",
                host: "ops.example.com",
              },
              arguments: "{}",
              requested_by: { kind: "user", id: editor.id, name: editor.name },
              allowed_actions: ["approve", "reject"],
            }),
          ],
          next_cursor: null,
          total_count: 1,
        },
      },
    })
    await renderSignedIn(pane(request))
    expect(
      await screen.findByRole("region", { name: "restart_pod" })
    ).toBeVisible()
    expect(
      screen.getByRole("button", { name: "Approve and run" })
    ).toBeEnabled()
  })

  it("puts an earlier message back in the box to edit and send again", async () => {
    const request = run({ ...ended, state: "failed", status: "failed" })
    serve(request)
    const { user } = await renderSignedIn(pane(request))
    await user.click(
      await screen.findByRole("button", { name: "Edit and send again" })
    )
    expect(
      screen.getByRole("textbox", { name: "Message the agent" })
    ).toHaveTextContent(prompt)
  })

  it("shows no composer in a read-only chat", async () => {
    const request = run({
      ...ended,
      state: "failed",
      status: "failed",
      read_only: true,
    })
    serve(request)
    await renderSignedIn(pane(request))
    expect(await screen.findByText(prompt)).toBeVisible()
    expect(
      screen.queryByRole("textbox", { name: "Message the agent" })
    ).toBeNull()
  })

  it("retries a chat that could not load", async () => {
    const request = run({ ...ended, state: "failed", status: "failed" })
    let refuses = true
    serve(request, {
      routes: {
        "GET /chats/c1/messages": () =>
          refuses
            ? problem(400, "invalid", "no chat")
            : chatMessages([chatMessage({ body: prompt })]),
      },
    })
    const { user } = await renderSignedIn(pane(request))
    expect(await screen.findByText("Could not load this chat")).toBeVisible()
    refuses = false
    await user.click(screen.getByRole("button", { name: "Retry" }))
    expect(await screen.findByText(prompt)).toBeVisible()
  })

  it("edits and removes a queued follow-up", async () => {
    const queued = fixture(componentSchemas.QueuedTurn, {
      thread_id: null,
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
    const api = serve(run(), {
      chat: { queued_turn: queued },
      routes: {
        "PUT /chats/c1/queued-turn": fixture(componentSchemas.Chat, {
          id: "c1",
          queued_turn: queued,
        }),
        "DELETE /chats/c1/queued-turn": problem(409, "queued_turn_starting"),
      },
    })
    const { user } = await renderSignedIn(pane(run()))
    const row = await screen.findByRole("region", { name: "Queued message" })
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
        context: [{ kind: "service", id: "payments", parent_id: "tempo" }],
      })
    )
    await user.click(await within(row).findByRole("button", { name: "Remove" }))
    expect(
      await within(row).findByText(
        "The queued follow-up is already starting, so it can no longer change."
      )
    ).toBeVisible()
  })
})
