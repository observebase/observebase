import { useState } from "react"
import { screen, waitFor, within } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture, type Partially } from "@/test/api-fixtures"
import type { ObservebaseRequest } from "@/observebase/queries"
import { chatMessage, chatMessages } from "@/test/chat-messages"
import { envelopeFixture } from "@/test/fake-server"
import { fakeApi, renderSignedIn } from "@/test/signed-in"

import { DashboardChat } from "./dashboard-chat"
import type { Chat } from "./chats-queries"

vi.mock("@/lib/scoped-storage", () => ({
  scopedKey: (base: string) => `${base}:u1`,
}))

afterEach(() => {
  sessionStorage.clear()
})

function chat(patch: Partially<Chat>): Chat {
  return fixture(componentSchemas.Chat, {
    title: "Why is it slow",
    visibility: "private",
    subject: { kind: "dashboard", id: "d1" },
    dashboard_id: "d1",
    dashboard_title: "Checkout",
    last_turn_at: "2026-11-25T09:05:00Z",
    owner: { kind: "user", name: "Grace" },
    read_only: false,
    ...patch,
  })
}

function serve(
  chats: Chat[],
  messages = [chatMessage({ id: "m1", body: "Why is it slow?" })],
  turns: ObservebaseRequest[] = [],
  role: "viewer" | "commenter" = "commenter"
) {
  return fakeApi({
    "GET /agent": fixture(componentSchemas.AgentInfo, { available: true }),
    "GET /dashboards/d1": envelopeFixture(
      {
        specVersion: "0",
        title: "Checkout",
        time: { from: "now-1h", to: "now" },
        panels: [],
      },
      { id: "d1", role }
    ),
    "GET /chats": fixture(componentSchemas.ChatList, {
      chats,
      next_cursor: null,
      total_count: chats.length,
    }),
    ...Object.fromEntries(
      chats.map((each) => [`GET /chats/${each.id}`, { chat: each, turns }])
    ),
    ...Object.fromEntries(
      turns.map((turn) => [`GET /runs/${turn.id}`, { request: turn }])
    ),
    ...Object.fromEntries(
      chats.map((each) => [
        `GET /chats/${each.id}/messages`,
        chatMessages(messages, { chat_id: each.id, read_only: each.read_only }),
      ])
    ),
  })
}

function renderChat(onOpenChat = vi.fn(), chatId: string | null = "c1") {
  return renderSignedIn(
    <DashboardChat
      dashboardId="d1"
      dashboardTitle="Checkout"
      chatId={chatId ?? undefined}
      onOpenChat={onOpenChat}
    />
  )
}

describe("DashboardChat", () => {
  it("says who reads the chat in a chip beside a New chat button", async () => {
    serve([chat({ id: "c1" })])
    const onOpenChat = vi.fn()
    const { user } = await renderChat(onOpenChat)

    expect(await screen.findByText("Why is it slow?")).toBeVisible()
    expect(screen.getByText("Only you")).toBeVisible()
    expect(screen.queryByText(/Only you and Superusers/)).toBeNull()
    expect(screen.queryByRole("combobox", { name: "Chat" })).toBeNull()
    await user.click(screen.getByRole("button", { name: "New chat" }))
    expect(onOpenChat).toHaveBeenCalledWith("new")
  })

  it("opens the latest chat and offers no picker for the others", async () => {
    serve([chat({ id: "c1" }), chat({ id: "c2", title: "Older question" })])
    await renderChat()

    expect(await screen.findByText("Why is it slow?")).toBeVisible()
    expect(screen.queryByRole("combobox", { name: "Chat" })).toBeNull()
    expect(screen.getByRole("button", { name: "New chat" })).toBeEnabled()
  })

  it("reaches older chats from History, in the panel, and keeps an unsent text", async () => {
    const api = serve([
      chat({ id: "c1" }),
      chat({ id: "c2", title: "Older question" }),
    ])
    const onOpenChat = vi.fn()
    const { user } = await renderChat(onOpenChat)
    await screen.findByText("Why is it slow?")
    await user.type(screen.getByRole("textbox"), "not sent yet")
    const history = screen.getByRole("button", { name: "History" })
    await user.click(history)
    expect(history).toHaveAttribute("aria-expanded", "true")
    const older = await screen.findByRole("button", { name: /^Older question/ })
    expect(screen.queryByRole("button", { name: "Save prompt" })).toBeNull()
    expect(
      api.requests
        .filter((sent) => sent.path === "/chats")
        .map((sent) => Object.fromEntries(sent.search))
    ).toContainEqual({
      dashboard_id: "d1",
      visibility: "private",
      limit: "20",
      offset: "0",
    })
    await user.click(older)
    expect(onOpenChat).toHaveBeenCalledWith("c2")
    expect(history).toHaveAttribute("aria-expanded", "false")
    expect(history).toHaveFocus()
    expect(screen.getByRole("textbox")).toHaveTextContent("not sent yet")
  })

  it.each([
    ["another chat", { chatId: "c2" }],
    [
      "a panel to ask about",
      { panel: { id: "p1", title: "Errors", onRemove: vi.fn() } },
    ],
  ])("closes History when the page opens %s", async (_, opened) => {
    serve([chat({ id: "c1" }), chat({ id: "c2", title: "Older question" })])
    function Page() {
      const [elsewhere, setElsewhere] = useState(false)
      return (
        <>
          <button onClick={() => setElsewhere(true)}>Open elsewhere</button>
          <DashboardChat
            dashboardId="d1"
            dashboardTitle="Checkout"
            chatId="c1"
            onOpenChat={vi.fn()}
            {...(elsewhere ? opened : {})}
          />
        </>
      )
    }
    const { user } = await renderSignedIn(<Page />)
    const history = await screen.findByRole("button", { name: "History" })
    await user.click(history)
    expect(history).toHaveAttribute("aria-expanded", "true")
    await user.click(screen.getByRole("button", { name: "Open elsewhere" }))
    expect(
      await screen.findByRole("button", { name: "History" })
    ).toHaveAttribute("aria-expanded", "false")
    expect(await screen.findByRole("textbox")).toBeVisible()
  })

  it("names the owner when a Superuser reads someone's chat", async () => {
    serve([chat({ id: "c1", read_only: true })])
    await renderChat()

    expect(await screen.findByText("Only Grace")).toBeVisible()
  })

  it("opens the chat with the newest last message, whatever is pinned", async () => {
    serve([
      chat({
        id: "c1",
        pinned_at: "2026-11-01T00:00:00Z",
        last_turn_at: "2026-11-20T09:00:00Z",
      }),
      chat({ id: "c2", last_turn_at: "2026-11-25T09:00:00Z" }),
    ])
    const onOpenChat = vi.fn()
    await renderChat(onOpenChat, null)

    await waitFor(() =>
      expect(onOpenChat).toHaveBeenCalledWith("c2", { replace: true })
    )
  })

  it("names another dashboard's chat in a link to its page", async () => {
    serve([
      chat({
        id: "c1",
        dashboard_id: "d9",
        dashboard_title: "Payments",
        subject: { kind: "dashboard", id: "d9" },
      }),
    ])
    await renderChat()

    const link = await screen.findByRole("link", { name: "About Payments" })
    expect(link).toHaveAttribute("href", "/chats/c1")
    expect(screen.queryByText(/This chat is not about/)).toBeNull()
  })

  it("shows a message's thread as one line that opens beside the chat on the same page", async () => {
    serve(
      [chat({ id: "c1" })],
      [
        chatMessage({
          id: "m1",
          body: "Why is it slow?",
          thread: {
            replies: 2,
            last_reply_at: null,
            resolved_at: null,
            queued_turn: null,
            digest: fixture(componentSchemas.ThreadDigest, {
              v: 1,
              root: "Why is it slow?",
              answer: { title: "Retries from one pod" },
            }),
          },
        }),
      ]
    )
    await renderChat()

    const card = await screen.findByRole("link", {
      name: "Open thread: Retries from one pod",
    })
    const href = expect.stringMatching(/\?tab=chat&chat=c1&open=m1$/) as string
    expect(card).toHaveAttribute("href", href)
    expect(
      screen.getByRole("link", { name: "Reply in thread" })
    ).toHaveAttribute("href", href)
  })

  it("asks from a one-line composer, like the chat page", async () => {
    serve([chat({ id: "c1" })])
    await renderChat()

    const field = await screen.findByRole("textbox")
    expect(field).toHaveAttribute("placeholder", "Ask about this dashboard")
    const form = field.closest("form")
    expect(form).toHaveAttribute("data-size", "line")
  })

  it.each([
    ["in the composer for the user's own run", "u1", "Stop the run"],
    ["beside the answer for another user's run", "u2", "Stop"],
  ])("offers Stop once, %s", async (_, requester, name) => {
    serve(
      [chat({ id: "c1" })],
      [
        chatMessage({
          id: "m1",
          body: "Why is it slow?",
          run: { id: "r1", kind: "ask", state: "running" },
        }),
      ],
      [
        fixture(componentSchemas.AgentRequest, {
          id: "r1",
          status: "running",
          state: "running",
          finished_at: null,
          can_cancel: true,
          requested_by: { kind: "user", id: requester, name: "Ada" },
        }),
      ]
    )
    await renderChat()

    const answer = await screen.findByRole("article", { name: /^Observer,/ })
    expect(within(answer).getByRole("status")).toHaveTextContent("Thinking")
    const stops = await screen.findAllByRole("button", { name: /^Stop/ })
    expect(stops).toHaveLength(1)
    expect(stops[0]).toHaveAccessibleName(name)
    expect(screen.queryByText(/^Run in progress/)).toBeNull()
  })

  it("leaves out the composer when another user's chat is read only", async () => {
    serve([chat({ id: "c1", read_only: true })])
    await renderChat()

    expect(await screen.findByText("Why is it slow?")).toBeVisible()
    expect(screen.queryByRole("textbox")).toBeNull()
  })

  it("starts a new chat from the one-line composer", async () => {
    serve([chat({ id: "c1" })])
    await renderChat(vi.fn(), "new")

    const field = await screen.findByRole("textbox")
    expect(field).toHaveAttribute("placeholder", "Ask about this dashboard")
    expect(field.closest("form")).toHaveAttribute("data-size", "line")
  })

  it("keeps typing in the message box while the first message opens its chat", async () => {
    let open = () => {}
    const opened = new Promise<void>((resolve) => {
      open = resolve
    })
    const started = chat({ id: "c5" })
    fakeApi({
      "GET /agent": fixture(componentSchemas.AgentInfo, { available: true }),
      "GET /chats": fixture(componentSchemas.ChatList, {
        chats: [],
        next_cursor: null,
      }),
      "POST /runs": {
        request: fixture(componentSchemas.AgentRequest, {
          id: "r5",
          chat_id: "c5",
        }),
      },
      "GET /chats/c5": async () => {
        await opened
        return { chat: started, turns: [] }
      },
      "GET /chats/c5/messages": chatMessages([], { chat_id: "c5" }),
    })
    function OpenedChat() {
      const [chatId, setChatId] = useState("new")
      return (
        <DashboardChat
          dashboardId="d1"
          dashboardTitle="Checkout"
          chatId={chatId}
          onOpenChat={setChatId}
        />
      )
    }
    const { user } = await renderSignedIn(<OpenedChat />)
    await user.type(await screen.findByRole("textbox"), "Why?{Enter}")
    await waitFor(() => expect(screen.getByRole("textbox")).toHaveValue(""))
    await user.keyboard("and")
    expect(screen.getByRole("textbox")).toHaveValue("and")

    open()
    await screen.findByRole("region", { name: "Conversation" })
    expect(screen.getByRole("textbox")).toHaveFocus()
    await user.keyboard(" then")
    expect(screen.getByRole("textbox")).toHaveValue("and then")
  })

  it.each([
    ["a new chat", []],
    ["an existing chat, which stays readable", [chat({ id: "c1" })]],
  ])(
    "tells a reader without Comment that asking needs it, in %s",
    async (_, chats) => {
      serve(chats, undefined, [], "viewer")
      await renderChat(vi.fn(), chats.length === 0 ? "new" : "c1")

      expect(
        await screen.findByText(
          "You can read your chats about this dashboard. Users who can comment ask here."
        )
      ).toBeVisible()
      expect(screen.queryByRole("textbox")).toBeNull()
      if (chats.length > 0) {
        expect(await screen.findByText("Why is it slow?")).toBeVisible()
      }
    }
  )
})
