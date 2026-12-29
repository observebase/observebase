import { screen, waitFor, within } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import type { RequestSummary } from "@/observebase/queries"
import { usePromptPanel } from "@/prompts/prompt-panel-store"
import { fixture, type Partially } from "@/test/api-fixtures"
import { editor, fakeApi, problem, renderSignedIn } from "@/test/signed-in"

import { ChatHistory } from "./chat-history"
import type { Chat } from "./chats-queries"
import { useHistoryPanel } from "./history-store"

function request(patch: Partially<RequestSummary> = {}): RequestSummary {
  return fixture(componentSchemas.RequestSummary, {
    id: "r1",
    title: "Slow checkout",
    prompt: "Why is checkout slow?",
    kind: "build",
    intent: "ask",
    base_version: null,
    comment_id: null,
    state: "succeeded",
    status: "succeeded",
    result_kind: "answer",
    dashboard_id: "d1",
    dashboard_title: "Checkout",
    observation_id: null,
    observation_title: null,
    pinned_at: null,
    created_at: "2026-11-25T09:00:00Z",
    ...patch,
  })
}

function chatRow(patch: Partially<Chat> = {}): Chat {
  return fixture(componentSchemas.Chat, {
    id: "c1",
    title: "Slow checkout",
    subject: { kind: "home", id: null },
    dashboard_id: "d1",
    dashboard_title: "Checkout",
    observation_id: null,
    pinned_at: null,
    last_turn_at: "2026-11-25T09:00:00Z",
    turns: 2,
    last_turn: {
      id: "r2",
      state: "succeeded",
      prompt: "Why is checkout slow?",
      investigation: false,
    },
    ...patch,
  })
}

function list(chats: Chat[], total = chats.length) {
  return { chats, next_cursor: null, total_count: total }
}

function page(requests: RequestSummary[], next: string | null = null) {
  return { requests, next_cursor: next, summary: null }
}

function imported(
  id: string,
  counts: Partial<Record<"total" | "unverified" | "placeholder", number>>
) {
  return fixture(componentSchemas.ImportMeta, {
    id,
    dashboard_id: `d-${id}`,
    title: `Imported ${id}`,
    counts: {
      total: 1,
      imported: 1,
      partial: 0,
      placeholder: 0,
      unverified: 0,
      ...counts,
    },
    created_at: "2026-11-25T09:00:00Z",
  })
}

beforeEach(() => {
  useHistoryPanel.setState({ open: true, tab: "chats" })
})

afterEach(() => {
  usePromptPanel.setState({ target: null })
})

describe("ChatHistory", () => {
  it("groups one's chats, one row each, and opens the one picked", async () => {
    fakeApi({
      "GET /chats": list([
        chatRow(),
        chatRow({
          id: "c2",
          title: "Pinned chat",
          pinned_at: "2026-11-25T10:00:00Z",
        }),
      ]),
    })
    const { user, router } = await renderSignedIn(
      <ChatHistory currentChatId="c1" />
    )

    const pinned = await screen.findByRole("region", { name: "Pinned" })
    expect(within(pinned).getByText("Pinned chat")).toBeVisible()
    const checkout = screen.getByRole("region", { name: "Checkout" })
    const row = within(checkout).getByRole("button", { name: /^Slow checkout/ })
    expect(row).toHaveAttribute("aria-current", "true")
    expect(row).not.toHaveTextContent("Done")
    await user.click(row)
    await waitFor(() =>
      expect(router.state.location.pathname).toBe("/chats/c1")
    )
  })

  it("searches the chats", async () => {
    const api = fakeApi({
      "GET /chats": (sent: { search: URLSearchParams }) =>
        sent.search.get("q") === null ? list([chatRow()]) : list([]),
    })
    const { user } = await renderSignedIn(<ChatHistory />)
    await screen.findByText("Slow checkout")
    await user.type(
      screen.getByRole("searchbox", { name: "Search chats" }),
      "nothing"
    )
    expect(await screen.findByText('No chats match "nothing".')).toBeVisible()
    expect(api.requests.at(-1)?.search.get("q")).toBe("nothing")
  })

  it("invites a first chat", async () => {
    fakeApi({ "GET /chats": list([]) })
    await renderSignedIn(<ChatHistory />)
    expect(
      await screen.findByText(
        "No chats yet. Ask a question or for a dashboard to start one."
      )
    ).toBeVisible()
  })

  it("retries a list that could not load", async () => {
    let calls = 0
    fakeApi({
      "GET /chats": () =>
        ++calls === 1 ? problem(500, "internal") : list([chatRow()]),
    })
    const { user } = await renderSignedIn(<ChatHistory />)
    expect(await screen.findByText("Could not load your chats.")).toBeVisible()
    await user.click(screen.getByRole("button", { name: "Retry" }))
    expect(await screen.findByText("Slow checkout")).toBeVisible()
  })

  it("loads older chats on request until every chat is shown", async () => {
    const all = [chatRow(), chatRow({ id: "c3", title: "Older chat" })]
    const api = fakeApi({
      "GET /chats": (sent: { search: URLSearchParams }) =>
        sent.search.get("offset") === "0"
          ? list(all.slice(0, 1), all.length)
          : list(all.slice(1), all.length),
    })
    const { user } = await renderSignedIn(<ChatHistory />)
    await user.click(await screen.findByRole("button", { name: "Load more" }))
    expect(await screen.findByText("Older chat")).toBeVisible()
    expect(screen.getByText("Slow checkout")).toBeVisible()
    expect(api.requests.at(-1)?.search.get("limit")).toBe("20")
    expect(screen.queryByRole("button", { name: "Load more" })).toBeNull()
  })

  it("keeps the loaded chats when older ones cannot load", async () => {
    fakeApi({
      "GET /chats": (sent: { search: URLSearchParams }) =>
        sent.search.get("offset") === "0"
          ? list([chatRow()], 2)
          : problem(503, "unavailable"),
    })
    const { user } = await renderSignedIn(<ChatHistory />)
    await user.click(await screen.findByRole("button", { name: "Load more" }))
    expect(await screen.findByRole("alert")).toHaveTextContent(
      "Could not load more chats."
    )
    expect(screen.getByText("Slow checkout")).toBeVisible()
  })

  it("saves the question of a Home chat for later", async () => {
    fakeApi({ "GET /chats": list([chatRow()]) })
    const { user } = await renderSignedIn(<ChatHistory />)
    await user.click(await screen.findByRole("button", { name: "Save prompt" }))
    expect(usePromptPanel.getState().target).toEqual({
      kind: "create",
      body: "Why is checkout slow?",
      returnFocusId: "history-save-prompt-c1",
    })
  })

  it("offers no prompt saving to a viewer", async () => {
    fakeApi({ "GET /chats": list([chatRow()]) })
    await renderSignedIn(<ChatHistory />, {
      principal: { ...editor, role: "viewer" },
    })
    await screen.findByText("Slow checkout")
    expect(screen.queryByRole("button", { name: "Save prompt" })).toBeNull()
  })

  it("deletes the open chat and leaves for Observebase", async () => {
    const api = fakeApi({
      "GET /chats": list([chatRow()]),
      "GET /runs": page([request({ id: "c1", chat_id: "c1" })]),
      "POST /chats/c1/archive": undefined,
    })
    const { user, router } = await renderSignedIn(
      <ChatHistory currentChatId="c1" />
    )
    await user.click(
      await screen.findByRole("button", { name: "Chat actions: Slow checkout" })
    )
    await user.click(await screen.findByRole("menuitem", { name: "Archive" }))
    const dialog = await screen.findByRole("alertdialog")
    await user.click(
      await within(dialog).findByRole("button", { name: "Archive chat" })
    )
    await waitFor(() => expect(router.state.location.pathname).toBe("/ask"))
    expect(api.sent("POST", "/chats/c1/archive")).toHaveLength(1)
  })

  it("starts a rename without the cut mark and names the observation it renames", async () => {
    fakeApi({
      "GET /chats": list([
        chatRow({
          title: "Why is checkout slow in the...",
          dashboard_id: null,
        }),
      ]),
      "GET /runs": page([
        request({
          id: "c1",
          chat_id: "c1",
          result_kind: "observation",
          observation_id: "o1",
          observation_title: "Checkout latency",
        }),
      ]),
    })
    const { user } = await renderSignedIn(<ChatHistory />)
    await user.click(
      await screen.findByRole("button", {
        name: "Chat actions: Why is checkout slow in the...",
      })
    )
    await user.click(await screen.findByRole("menuitem", { name: "Rename" }))
    const field = screen.getByRole("textbox", { name: "Chat title" })
    expect(field).toHaveValue("Why is checkout slow in the")
    await waitFor(() =>
      expect(field).toHaveAccessibleDescription(
        'Also renames the observation "Checkout latency" when you can edit it.'
      )
    )
  })

  it("renames a chat in place", async () => {
    const api = fakeApi({
      "GET /chats": list([chatRow()]),
      "PATCH /runs/c1": {
        request: fixture(componentSchemas.AgentRequest, { id: "c1" }),
      },
    })
    const { user } = await renderSignedIn(<ChatHistory />)
    await user.click(
      await screen.findByRole("button", { name: "Chat actions: Slow checkout" })
    )
    await user.click(await screen.findByRole("menuitem", { name: "Rename" }))
    await user.type(
      screen.getByRole("textbox", { name: "Chat title" }),
      " now{Enter}"
    )
    await waitFor(() =>
      expect(api.sent("PATCH", "/runs/c1")[0]?.body).toEqual({
        title: "Slow checkout now",
      })
    )
  })

  it("lists imports with their status", async () => {
    useHistoryPanel.setState({ tab: "imports" })
    fakeApi({
      "GET /chats": list([]),
      "GET /imports": {
        imports: [
          imported("i1", { total: 3, unverified: 2 }),
          imported("i2", { placeholder: 1 }),
          imported("i3", {}),
        ],
        next_cursor: null,
      },
    })
    await renderSignedIn(<ChatHistory />)
    expect(
      await screen.findByRole("link", { name: /Imported i1/ })
    ).toHaveTextContent("2 unverified")
    expect(screen.getByRole("link", { name: /Imported i1/ })).toHaveTextContent(
      "3 panels"
    )
    expect(screen.getByRole("link", { name: /Imported i2/ })).toHaveTextContent(
      "1 placeholder"
    )
    expect(screen.getByRole("link", { name: /Imported i3/ })).toHaveTextContent(
      "Imported"
    )
  })

  it("invites a first import and retries a failed list", async () => {
    useHistoryPanel.setState({ tab: "imports" })
    let calls = 0
    fakeApi({
      "GET /chats": list([]),
      "GET /imports": () =>
        ++calls === 1
          ? problem(500, "internal")
          : { imports: [], next_cursor: null },
    })
    const { user } = await renderSignedIn(<ChatHistory />)
    expect(
      await screen.findByText("Could not load your imports.")
    ).toBeVisible()
    await user.click(screen.getByRole("button", { name: "Retry" }))
    expect(await screen.findByText("No imports yet.")).toBeVisible()
  })

  it("loads more imports and switches tabs", async () => {
    useHistoryPanel.setState({ tab: "imports" })
    fakeApi({
      "GET /chats": list([chatRow()]),
      "GET /imports": (sent: { search: URLSearchParams }) => ({
        imports: [
          imported(sent.search.get("cursor") === null ? "i1" : "i2", {}),
        ],
        next_cursor: sent.search.get("cursor") === null ? "next" : null,
      }),
    })
    const { user } = await renderSignedIn(<ChatHistory />)
    await user.click(await screen.findByRole("button", { name: "Load more" }))
    expect(
      await screen.findByRole("link", { name: /Imported i2/ })
    ).toBeVisible()
    await user.click(screen.getByRole("tab", { name: "Chats" }))
    expect(useHistoryPanel.getState().tab).toBe("chats")
    expect(await screen.findByText("Slow checkout")).toBeVisible()
  })
})
