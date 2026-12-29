import { screen, waitFor } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { chatMessage, chatMessages } from "@/test/chat-messages"
import { observerActor, runQuestion } from "@/test/run-question"
import { request } from "@/test/thread-fixtures"
import {
  ActionsHost,
  LeadHost,
  fakeApi,
  problem,
  renderSignedIn,
} from "@/test/signed-in"

import { AgentRunRoute } from "./agent-run-route"

function customAgent(chatId: string | null) {
  return fixture(componentSchemas.CustomAgent, {
    id: "a1",
    name: "Checkout watcher",
    owner: { kind: "user", id: "u1", name: "Ada Lovelace" },
    tell: {
      users: [{ id: "u2", name: "Grace" }],
      teams: [{ id: "t1", name: "Payments" }],
    },
    chat_id: chatId,
    model: null,
    effort: null,
    a2a: null,
    runs: null,
  })
}

function routes(chatId: string | null) {
  return {
    "GET /agent": fixture(componentSchemas.AgentInfo, {
      available: true,
      model: "m1",
      effort: null,
    }),
    "GET /custom-agents/a1": customAgent(chatId),
    "GET /custom-agents/a1/threads": {
      threads: [
        {
          kind: "thread",
          thread_id: "m1",
          firing_id: null,
          root_kind: "wake",
          at: "2026-12-09T13:41:00Z",
          text: "5xx rate above 2% for 5 minutes",
          by: null,
          trigger_id: null,
          trigger_kind: "rule",
          reason: null,
          reason_text: null,
          run: null,
          finding: null,
          replies: 0,
          question: null,
        },
      ],
      next_cursor: null,
    },
    "GET /chats/c1/messages": chatMessages([
      chatMessage({ id: "m1", body: "Deploy woke it" }),
    ]),
    "GET /chats/c1": fixture(componentSchemas.ChatDetail, {
      chat: fixture(componentSchemas.Chat, {
        id: "c1",
        title: "Checkout watcher",
        queued_turn: null,
      }),
      turns: [],
    }),
    "GET /threads/m1/messages": fixture(componentSchemas.ThreadPage, {
      threads: [],
      messages: [],
      next_cursor: null,
      can_comment: true,
    }),
  }
}

describe("a run of a custom agent", () => {
  it("opens in the centre with the wake card and a way back to the agent", async () => {
    fakeApi(routes("c1"))
    await renderSignedIn(
      <LeadHost>
        <ActionsHost>
          <AgentRunRoute customAgentId="a1" threadId="m1" />
        </ActionsHost>
      </LeadHost>
    )
    expect(
      await screen.findByRole("link", { name: "Back to Checkout watcher" })
    ).toHaveAttribute("href", "/agents/custom/a1")
    expect(
      await screen.findByText("5xx rate above 2% for 5 minutes")
    ).toBeVisible()
    expect(screen.getByText("Ada Lovelace")).toBeVisible()
    expect(
      screen.getByText("Tells Grace, Payments if it finds something")
    ).toBeVisible()
    expect(screen.queryByRole("textbox", { name: "Message" })).toBeNull()
  })

  it("offers to ask about the run in the person's own chat instead of a reply", async () => {
    fakeApi({
      ...routes("c1"),
      "GET /custom-agents/a1": {
        ...customAgent("c1"),
        state: "active",
        may_ask: true,
      },
      "GET /chats/c1/messages": chatMessages([
        chatMessage({
          id: "m1",
          body: "Deploy woke it",
          run: { id: "r1", kind: "investigate", state: "succeeded" },
        }),
      ]),
      "GET /runs/r1": {
        request: fixture(componentSchemas.AgentRequest, {
          id: "r1",
          state: "succeeded",
          status: "succeeded",
        }),
      },
    })
    await renderSignedIn(
      <LeadHost>
        <ActionsHost>
          <AgentRunRoute customAgentId="a1" threadId="m1" />
        </ActionsHost>
      </LeadHost>
    )
    expect(
      await screen.findByRole("link", { name: "Ask about this run" })
    ).toHaveAttribute("href", "/agents/custom/a1?about=r1")
    expect(screen.queryByRole("textbox", { name: "Message" })).toBeNull()
  })

  it("marks a reply as the answer to the question its agent waits on", async () => {
    const api = fakeApi({
      ...routes("c1"),
      "GET /chats/c1": () => problem(404, "not_found"),
      "GET /runs/r1": { request: request() },
      "GET /chats/c1/messages": chatMessages([
        chatMessage({
          id: "m1",
          kind: "wake",
          body: "5xx rate above 2% for 5 minutes",
          thread: {
            replies: 1,
            last_reply_at: null,
            resolved_at: null,
            queued_turn: null,
            question: {
              agent: { kind: "a2a", id: "a1", name: "Triage" },
              text: "Which region?",
            },
            digest: {
              v: 1,
              root: "5xx rate above 2% for 5 minutes",
              run: { id: "r1", state: "input_required", result_kind: "" },
            },
          },
        }),
      ]),
      "POST /chats": fixture(componentSchemas.Chat, {
        id: "own",
        title: "Triage",
        queued_turn: null,
      }),
      "POST /chats/own/messages": fixture(componentSchemas.ChatPosted, {
        chat_id: "c1",
        message_id: "m3",
        thread_id: "m1",
        to: "agent",
      }),
    })
    const { user } = await renderSignedIn(
      <LeadHost>
        <ActionsHost>
          <AgentRunRoute customAgentId="a1" threadId="m1" />
        </ActionsHost>
      </LeadHost>
    )
    await user.type(
      await screen.findByRole("textbox", { name: "Message" }),
      "eu-west"
    )
    expect(
      await screen.findByText("Your reply answers Triage's question.")
    ).toBeVisible()
    await user.click(screen.getByRole("button", { name: "Send answer" }))
    await waitFor(() =>
      expect(api.sent("POST", "/chats/own/messages")[0]?.body).toMatchObject({
        body: "eu-west",
        thread_id: "m1",
      })
    )
    expect(api.sent("POST", "/chats")[0]?.body).toEqual({
      subject: { kind: "agent", id: "a1" },
    })
  })

  it("shows the question of the agent as a card, with no reply box", async () => {
    const question = runQuestion()
    const run = { id: "r1", kind: "investigate", state: "input_required" }
    const thread = fixture(componentSchemas.ChatMessageThread, {
      replies: 1,
      last_reply_at: null,
      resolved_at: null,
      queued_turn: null,
      question: {
        agent: { kind: "custom", id: "a1", name: "Checkout watcher" },
        text: "Which one should I look into first?",
      },
      digest: fixture(componentSchemas.ThreadDigest, {
        v: 1,
        root: "",
        run: { id: "r1", state: "input_required", result_kind: "none" },
      }),
    })
    fakeApi({
      ...routes("c1"),
      "GET /chats/c1": fixture(componentSchemas.ChatDetail, {
        chat: fixture(componentSchemas.Chat, {
          id: "c1",
          visibility: "private",
          queued_turn: null,
        }),
        turns: [],
      }),
      "GET /runs/r1": {
        request: request({ state: "input_required", question }),
      },
      "GET /chats/c1/messages": ({ search }: { search: URLSearchParams }) =>
        search.get("thread_id") === null
          ? chatMessages([chatMessage({ id: "m1", run, thread })])
          : chatMessages([
              chatMessage({
                id: "m2",
                actor: { ...observerActor, label: "Checkout watcher" },
                run,
                question,
              }),
            ]),
    })
    await renderSignedIn(
      <LeadHost>
        <ActionsHost>
          <AgentRunRoute customAgentId="a1" threadId="m1" />
        </ActionsHost>
      </LeadHost>
    )
    expect(
      await screen.findByRole("group", {
        name: "Checkout watcher asks Waiting on you",
      })
    ).toBeVisible()
    expect(screen.getAllByText(/^Paused/)).toHaveLength(1)
    expect(screen.queryByRole("textbox", { name: "Message" })).toBeNull()
  })

  it("says so when the agent has no chat", async () => {
    fakeApi(routes(null))
    await renderSignedIn(<AgentRunRoute customAgentId="a1" threadId="m1" />)
    expect(await screen.findByText("Thread not found")).toBeVisible()
  })

  it("keeps a deleted agent's thread readable under the deleted heading with no composer", async () => {
    fakeApi({
      ...routes("c1"),
      "GET /custom-agents/a1": {
        ...customAgent("c1"),
        allowed_actions: [],
        may_ask: false,
        deleted_at: "2026-12-10T09:00:00Z",
      },
      "GET /chats/c1/messages": chatMessages(
        [chatMessage({ id: "m1", body: "Deploy woke it" })],
        { read_only: true }
      ),
    })
    await renderSignedIn(
      <LeadHost>
        <ActionsHost>
          <AgentRunRoute customAgentId="a1" threadId="m1" />
        </ActionsHost>
      </LeadHost>
    )
    expect(
      await screen.findByRole("heading", { name: "This agent was deleted" })
    ).toBeVisible()
    expect(
      screen.getByText(
        "Its chat and runs stay here, read only. No one can ask it anything new."
      )
    ).toBeVisible()
    expect(
      await screen.findByText("5xx rate above 2% for 5 minutes")
    ).toBeVisible()
    expect(screen.queryByRole("textbox", { name: "Message" })).toBeNull()
    expect(screen.queryByRole("button", { name: /resolve/i })).toBeNull()
    expect(screen.queryByRole("button", { name: /re-run/i })).toBeNull()
  })

  it("says the agent was deleted and where its runs are listed, with no retry", async () => {
    fakeApi({
      ...routes("c1"),
      "GET /custom-agents/a1": problem(
        404,
        "not_found",
        "custom agent not found"
      ),
    })
    await renderSignedIn(<AgentRunRoute customAgentId="a1" threadId="m1" />)
    expect(
      await screen.findByRole("heading", { name: "This agent was deleted" })
    ).toBeVisible()
    expect(
      screen.getByText("Its runs are listed in its observation and in Audit.")
    ).toBeVisible()
    expect(screen.queryByText("Could not load this run")).toBeNull()
    expect(screen.queryByRole("button", { name: "Retry" })).toBeNull()
  })
})
