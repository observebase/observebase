import { screen, waitFor, within } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { chatMessage, chatMessages } from "@/test/chat-messages"
import { must } from "@/test/must"
import { screenWidth } from "@/test/screen-width"
import { answeredWith, startedThread } from "@/test/started-threads"
import { request, routes } from "@/test/thread-fixtures"
import { renderApp, type Sent } from "@/test/web-app"

import type { Chat } from "../chats-queries"
import { useThreadList } from "./thread-list-store"

const title = "Compare p95 across 5 deploys"

function chatWith(
  threads: Chat["threads"],
  visibility: Chat["visibility"] = "private"
) {
  return fixture(componentSchemas.ChatDetail, {
    chat: fixture(componentSchemas.Chat, {
      id: "c1",
      title: "Checkout incident",
      visibility,
      dashboard_id: null,
      observation_id: null,
      read_only: false,
      queued_turn: null,
      threads,
    }),
    turns: [],
  })
}

function chatRoutes() {
  const thread = startedThread({ state: "succeeded", result: "p95 doubled" })
  return {
    ...routes(request()),
    "GET /chats/c1": chatWith({
      total: 2,
      running: 0,
      open: 1,
      resolved: 1,
    }),
    "GET /chats/c1/messages": ({ search }: Sent) =>
      search.get("thread_id") === null
        ? chatMessages(
            answeredWith([
              thread,
              startedThread({
                thread_id: "t2",
                title: "Kafka lag",
                state: "succeeded",
                resolved_at: "2026-11-26T09:00:00Z",
              }),
            ]).toReversed()
          )
        : chatMessages([]),
    "GET /runs/r8": { request: request({ id: "r8" }) },
    "POST /threads/t1/resolve": fixture(componentSchemas.Thread, { id: "t1" }),
  }
}

const threadsButton = { name: "Threads, 1 not resolved" }

afterEach(() => {
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
  useThreadList.setState(useThreadList.getInitialState())
  localStorage.clear()
})

describe("the list of threads in a chat", () => {
  it("opens beside the chat, and a thread goes back to it", async () => {
    vi.stubGlobal("innerWidth", 1440)
    screenWidth(1440)
    const { user, router } = renderApp("/chats/c1", { routes: chatRoutes() })
    await user.click(await screen.findByRole("button", threadsButton))
    const pane = await screen.findByRole("complementary", { name: "Threads" })
    await waitFor(() =>
      expect(within(pane).getByRole("heading", { level: 2 })).toHaveFocus()
    )
    expect(
      (await within(pane).findAllByRole("heading", { level: 3 })).map(
        ({ textContent }) => textContent
      )
    ).toEqual(["Done 1", "Resolved 1"])
    expect(screen.getByRole("region", { name: "Conversation" })).toBeVisible()

    await user.click(within(pane).getByRole("link", { name: /^Compare p95/ }))
    const thread = await screen.findByRole("complementary", { name: title })
    expect(router.state.location.pathname).toBe("/chats/c1/t/t1")
    expect(
      within(thread).getByRole("button", { name: "Resolve" })
    ).toBeVisible()
    await user.click(
      within(thread).getByRole("button", { name: "Back to threads" })
    )
    const list = await screen.findByRole("complementary", { name: "Threads" })
    await user.click(
      within(list).getByRole("button", { name: "Close threads" })
    )
    expect(screen.queryByRole("complementary")).toBeNull()
  })

  it("names the thread of an answer by the answer while its reply still runs", async () => {
    vi.stubGlobal("innerWidth", 1440)
    screenWidth(1440)
    const answered = request()
    const { user } = renderApp("/chats/c1", {
      routes: {
        ...chatRoutes(),
        "GET /chats/c1/messages": chatMessages([
          chatMessage({
            id: "m2",
            kind: "run",
            body: "Answered.",
            run: { id: answered.id, kind: "ask", state: "succeeded" },
            thread: fixture(componentSchemas.ChatMessage.shape.thread, {
              replies: 1,
              digest: null,
              question: null,
              resolved_at: null,
            }),
            threads: [
              startedThread({
                thread_id: "m2",
                title: "",
                request: "Answered.",
                run_id: "r9",
                parent_id: null,
              }),
            ],
          }),
        ]),
      },
    })
    await user.click(await screen.findByRole("button", threadsButton))
    const pane = await screen.findByRole("complementary", { name: "Threads" })
    expect(
      await within(pane).findByRole("link", {
        name: new RegExp(must(answered.finding?.title)),
      })
    ).toBeVisible()
    expect(within(pane).getByText("Working")).toBeVisible()
  })

  it("takes the place of an open thread", async () => {
    vi.stubGlobal("innerWidth", 1440)
    screenWidth(1440)
    const { user, router } = renderApp("/chats/c1/t/t1", {
      routes: chatRoutes(),
    })
    await screen.findByRole("complementary", { name: title })
    await user.click(await screen.findByRole("button", threadsButton))
    expect(
      await screen.findByRole("complementary", { name: "Threads" })
    ).toBeVisible()
    expect(screen.queryByRole("complementary", { name: title })).toBeNull()
    expect(router.state.location.pathname).toBe("/chats/c1")
  })

  it("is not offered in a shared chat, where every message counts as a thread", async () => {
    renderApp("/chats/c1", {
      routes: {
        ...chatRoutes(),
        "GET /chats/c1": chatWith(
          { total: 2, running: 0, open: 1, resolved: 1 },
          "shared"
        ),
      },
    })
    await screen.findByRole("link", { name: `Open thread: ${title}` })
    expect(screen.queryByRole("button", threadsButton)).toBeNull()
  })

  it("goes back to the chat from a thread that was opened there", async () => {
    vi.stubGlobal("innerWidth", 390)
    screenWidth(390)
    const { user, router } = renderApp("/chats/c1", { routes: chatRoutes() })
    await user.click(
      await screen.findByRole("link", { name: `Open thread: ${title}` })
    )
    expect(screen.queryByRole("link", { name: "Back to threads" })).toBeNull()
    await user.click(
      must((await screen.findAllByRole("link", { name: /^Back to/ }))[0])
    )
    expect(router.state.location.pathname).toBe("/chats/c1")
    expect(
      await screen.findByRole("region", { name: "Conversation" })
    ).toBeVisible()
  })

  it("fills a phone screen, and a thread goes back to it", async () => {
    vi.stubGlobal("innerWidth", 390)
    screenWidth(390)
    const { user } = renderApp("/chats/c1", { routes: chatRoutes() })
    await user.click(await screen.findByRole("button", threadsButton))
    const page = await screen.findByRole("region", { name: "Threads" })
    expect(screen.queryByRole("region", { name: "Conversation" })).toBeNull()
    await user.click(
      await within(page).findByRole("link", { name: /^Compare p95/ })
    )
    await user.click(
      must((await screen.findAllByRole("link", { name: "Back to threads" }))[0])
    )
    expect(await screen.findByRole("region", { name: "Threads" })).toBeVisible()
  })

  it.each([
    ["asks for no more messages once every thread is listed", 1, 0],
    ["asks for more messages while a thread is missing", 2, 1],
  ])("%s", async (_, total, pagesAsked) => {
    vi.stubGlobal("innerWidth", 1440)
    screenWidth(1440)
    const older = startedThread({
      thread_id: "t2",
      title: "Kafka lag",
      state: "succeeded",
    })
    const { user, calls } = renderApp("/chats/c1", {
      routes: {
        ...chatRoutes(),
        "GET /chats/c1": chatWith({
          total,
          running: 0,
          open: total,
          resolved: 0,
        }),
        "GET /chats/c1/messages": ({ search }: Sent) =>
          search.get("cursor") === null
            ? chatMessages(
                answeredWith([
                  startedThread({ state: "succeeded" }),
                ]).toReversed(),
                { next_cursor: "older" }
              )
            : chatMessages(
                [
                  chatMessage({ id: "m0", threads: [older] }),
                  chatMessage({ id: "m-1" }),
                ],
                { next_cursor: "oldest" }
              ),
      },
    })
    const olderPages = () =>
      calls("GET", "/chats/c1/messages").filter(
        ({ search }) => search.get("cursor") !== null
      )
    await user.click(
      await screen.findByRole("button", {
        name: `Threads, ${total} not resolved`,
      })
    )
    const pane = await screen.findByRole("complementary", { name: "Threads" })
    expect(
      await within(pane).findByRole("heading", { name: `Done ${total}` })
    ).toBeVisible()
    await new Promise((resolve) => setTimeout(resolve, 100))
    expect(olderPages()).toHaveLength(pagesAsked)
  })

  it("resolves a started thread", async () => {
    vi.stubGlobal("innerWidth", 1440)
    screenWidth(1440)
    const { user, calls } = renderApp("/chats/c1/t/t1", {
      routes: chatRoutes(),
    })
    await user.click(await screen.findByRole("button", { name: "Resolve" }))
    await waitFor(() =>
      expect(calls("POST", "/threads/t1/resolve")).toHaveLength(1)
    )
  })
})
