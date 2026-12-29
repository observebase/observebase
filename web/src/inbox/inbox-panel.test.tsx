import {
  act,
  renderHook,
  screen,
  waitFor,
  within,
} from "@testing-library/react"
import { toast } from "sonner"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture, type Partially } from "@/test/api-fixtures"
import { problem, serveApi } from "@/test/api-routes"
import { renderAuthed } from "@/test/authed-render"

import {
  DatasourceAccessDecision,
  decidedText,
  decisionText,
} from "./datasource-access"
import type { InboxItem } from "./inbox-item"
import { InboxPanel } from "./inbox-panel"
import {
  closeInboxIfOpen,
  inboxAfterNavigation,
  returnFocusFromInbox,
  toggleInboxFromKeys,
  useInboxPanelOpen,
  useInboxPanelStore,
} from "./inbox-panel-store"
import { useInboxCount, useInboxLive } from "./queries"
import { resetLiveToasts, useLiveInboxToasts } from "./use-live-toasts"
import { ApiError } from "@/api/errors"

vi.mock("sonner", async (importOriginal) => {
  const actual = await importOriginal<typeof import("sonner")>()
  return {
    ...actual,
    toast: Object.assign(vi.fn(), { success: vi.fn(), error: vi.fn() }),
  }
})

const ada = {
  kind: "user" as const,
  id: "u2",
  name: "Ada",
  label: "Ada",
  run_id: null,
}

function inboxItem(partial: Partially<InboxItem>): InboxItem {
  return fixture(componentSchemas.InboxItem, {
    type: "thread.mentioned",
    target: { kind: "thread", id: "t1" },
    actor: ada,
    data: {},
    reason: null,
    unread: false,
    state: "read",
    target_title: null,
    excerpt: null,
    question: null,
    chat_id: null,
    thread_id: null,
    dashboard_id: null,
    folder_id: null,
    created_at: "2026-12-01T10:00:00Z",
    ...partial,
  })
}

const initial = useInboxPanelStore.getState()

beforeEach(() => {
  useInboxPanelStore.setState(initial, true)
  resetLiveToasts()
  vi.mocked(toast).mockClear()
  vi.mocked(toast.success).mockClear()
  vi.mocked(toast.error).mockClear()
})

afterEach(() => {
  vi.unstubAllGlobals()
})

describe("inbox panel store", () => {
  it("opens with a choice, toggles and closes", () => {
    const { show, toggle } = useInboxPanelStore.getState()
    show({ view: "mentions", item: 4 })
    expect(useInboxPanelStore.getState()).toMatchObject({
      open: true,
      view: "mentions",
      item: 4,
      openings: 1,
    })
    toggle()
    expect(useInboxPanelStore.getState()).toMatchObject({
      open: false,
      item: null,
    })
    toggle()
    expect(useInboxPanelStore.getState()).toMatchObject({
      open: true,
      view: "mentions",
      openings: 2,
    })
    expect(closeInboxIfOpen()).toBe(true)
    expect(closeInboxIfOpen()).toBe(false)
  })

  it("opens a pending choice after navigating and closes on other moves", () => {
    useInboxPanelStore.getState().showAfterNavigation({ view: "proposals" })
    inboxAfterNavigation("/inbox", true)
    expect(useInboxPanelStore.getState().open).toBe(false)
    inboxAfterNavigation("/d/x", true)
    expect(useInboxPanelStore.getState()).toMatchObject({
      open: true,
      view: "proposals",
      pending: null,
    })
    inboxAfterNavigation("/d/x", false)
    expect(useInboxPanelStore.getState().open).toBe(true)
    inboxAfterNavigation("/d/y", true)
    expect(useInboxPanelStore.getState().open).toBe(false)
  })

  it("toggles from the keyboard and returns focus to the bell", () => {
    const bell = document.createElement("button")
    bell.dataset.inboxBell = ""
    document.body.append(bell)
    toggleInboxFromKeys()
    expect(useInboxPanelStore.getState().open).toBe(true)
    toggleInboxFromKeys()
    expect(useInboxPanelStore.getState().open).toBe(false)
    expect(document.activeElement).toBe(bell)
    bell.remove()
    expect(() => returnFocusFromInbox()).not.toThrow()
  })

  it("reports whether the panel is open", () => {
    const { result } = renderHook(() => useInboxPanelOpen())
    expect(result.current).toBe(false)
    act(() => useInboxPanelStore.getState().show())
    expect(result.current).toBe(true)
  })
})

describe("DatasourceAccessDecision", () => {
  it.each([
    ["grant", "Everyone can read CH now."],
    ["decline", "Declined. CH stays readable by Admins only."],
  ] as const)("words a %s decision", (decision, text) => {
    expect(decisionText(decision, "CH")).toBe(text)
  })

  it.each([
    [
      new ApiError(409, "request_decided", "x"),
      "Someone already decided this request.",
    ],
    [new ApiError(500, "internal", "Boom."), "Boom."],
    [new Error("x"), "The decision was not saved."],
  ])("explains a decision that did not save", (error, text) => {
    expect(decidedText(error)).toBe(text)
  })

  it("grants only after confirming and reports the outcome", async () => {
    const api = serveApi({ "POST /datasource-access-requests/r1/grant": {} })
    const onDecided = vi.fn()
    const { user } = renderAuthed(
      <DatasourceAccessDecision
        requestId="r1"
        name="CH"
        onDecided={onDecided}
      />
    )
    await user.click(await screen.findByRole("button", { name: "Grant" }))
    expect(
      screen.getByText(/Granting makes CH readable by everyone/)
    ).toBeInTheDocument()
    await user.click(screen.getByRole("button", { name: "Cancel" }))
    await user.click(screen.getByRole("button", { name: "Grant" }))
    await user.click(screen.getByRole("button", { name: "Open to everyone" }))
    expect(await screen.findByRole("status")).toHaveTextContent(
      "Everyone can read CH now."
    )
    expect(onDecided).toHaveBeenCalledWith("grant")
    expect(
      api.calls("POST", "/datasource-access-requests/r1/grant")
    ).toHaveLength(1)
  })

  it("says when someone else already decided", async () => {
    serveApi({
      "POST /datasource-access-requests/r1/decline": problem(
        409,
        "request_decided"
      ),
    })
    const { user } = renderAuthed(
      <DatasourceAccessDecision requestId="r1" name="CH" />
    )
    await user.click(await screen.findByRole("button", { name: "Decline" }))
    expect(await screen.findByRole("status")).toHaveTextContent(
      "Someone already decided this request."
    )
  })
})

describe("InboxPanel", () => {
  function serveInbox(
    items: InboxItem[],
    unread = 1,
    more: string | null = null
  ) {
    return serveApi({
      "GET /inbox": (request: Request) => {
        const search = new URL(request.url).searchParams
        if (search.get("cursor") === "next") {
          return {
            items: [
              inboxItem({ seq: 1, target: { kind: "proposal", id: "old" } }),
            ],
            next_cursor: null,
            unread_count: unread,
          }
        }
        return { items, next_cursor: more, unread_count: unread }
      },
      "POST /inbox/read": null,
      "PUT /inbox/items/5": null,
      "PUT /inbox/items/4": null,
      "POST /datasource-access-requests/ds1/grant": {},
    })
  }

  const mention = inboxItem({
    seq: 5,
    reason: "mention",
    unread: true,
    state: "unread",
    target: { kind: "thread", id: "t1" },
    data: { object: { kind: "observation", id: "o1" } },
    target_title: "Outage",
    excerpt: "Can you look?",
  })
  const general = inboxItem({
    seq: 4,
    type: "access_request.opened",
    reason: null,
    target: { kind: "webhook", id: "w1" },
    excerpt: "A long note",
  })

  it("lists what needs the reader and lets them read, finish and mark all read", async () => {
    const api = serveInbox([mention, general])
    act(() => useInboxPanelStore.getState().show())
    const { user } = renderAuthed(<InboxPanel />)
    const heading = await screen.findByRole("heading", { name: "Inbox" })
    await waitFor(() => expect(heading).toHaveFocus())
    expect(await screen.findByText("Needs you")).toBeInTheDocument()
    expect(screen.getByText("Other activity")).toBeInTheDocument()
    expect(screen.getByText("Mention")).toBeInTheDocument()
    expect(screen.getByText("Can you look?")).toBeInTheDocument()
    expect(
      screen.getByRole("link", { name: /mentioned you on Outage/ })
    ).toHaveAttribute("href", "/o/o1?thread=t1")

    await user.click(screen.getByRole("button", { name: "Mark as read" }))
    await waitFor(() =>
      expect(api.calls("PUT", "/inbox/items/5")[0]?.body).toEqual({
        unread: false,
      })
    )

    await user.click(
      screen.getAllByRole("button", { name: "Mark done" })[0] ?? heading
    )
    await waitFor(() =>
      expect(api.calls("PUT", "/inbox/items/5")[1]?.body).toEqual({
        done: true,
      })
    )
    expect(toast.success).toHaveBeenCalledWith("Marked done", expect.anything())

    await user.click(screen.getByRole("button", { name: "Mark all read" }))
    await waitFor(() =>
      expect(api.calls("POST", "/inbox/read")[0]?.body).toEqual({ seq: 5 })
    )

    const row = screen.getByRole("button", { name: /asked for comment access/ })
    expect(row).toHaveAttribute("aria-expanded", "false")
    await user.click(row)
    expect(row).toHaveAttribute("aria-expanded", "true")

    await user.click(screen.getByRole("button", { name: "Close Inbox" }))
    expect(useInboxPanelStore.getState().open).toBe(false)
  })

  it("moves between rows with the arrow keys and closes on Escape", async () => {
    serveInbox([mention, general])
    act(() => useInboxPanelStore.getState().show())
    const { user } = renderAuthed(<InboxPanel />)
    const link = await screen.findByRole("link", {
      name: /mentioned you on Outage/,
    })
    link.focus()
    await user.keyboard("{ArrowDown}")
    expect(
      screen.getByRole("button", { name: /asked for comment access/ })
    ).toHaveFocus()
    await user.keyboard("{ArrowUp}")
    expect(link).toHaveFocus()
    await user.keyboard("{Escape}")
    expect(useInboxPanelStore.getState().open).toBe(false)
  })

  it("reveals the item a link points to, loading more pages to find it", async () => {
    vi.stubGlobal(
      "IntersectionObserver",
      class {
        observe() {}
        disconnect() {}
      }
    )
    const api = serveInbox([mention], 1, "next")
    act(() => useInboxPanelStore.getState().show({ item: 1 }))
    renderAuthed(<InboxPanel />)
    const target = await screen.findByRole("link", { name: /proposal/ })
    await waitFor(() => expect(target).toHaveFocus())
    expect(target).toHaveAttribute("aria-current", "true")
    expect(
      api
        .calls("GET", "/inbox")
        .some((call) => call.search.includes("cursor=next"))
    ).toBe(true)
  })

  it("says when the linked item is gone", async () => {
    serveInbox([mention])
    act(() => useInboxPanelStore.getState().show({ item: 99 }))
    renderAuthed(<InboxPanel />)
    expect(
      await screen.findByText(
        "The item this link points to is not in this list any more."
      )
    ).toBeInTheDocument()
  })

  it("does not call a linked item gone once it was shown", async () => {
    const items = [mention]
    serveInbox(items)
    act(() => useInboxPanelStore.getState().show({ item: 5 }))
    renderAuthed(<InboxPanel />)
    await screen.findByRole("link", { name: /mentioned you on Outage/ })
    items.pop()
    act(() => useInboxPanelStore.getState().setView("mentions"))
    expect(
      await screen.findByText("No mentions or replies.")
    ).toBeInTheDocument()
    expect(screen.queryByText(/not in this list any more/)).toBeNull()
  })

  it("switches views and filters and explains empty lists", async () => {
    const api = serveInbox([], 0)
    act(() => useInboxPanelStore.getState().show())
    const { user } = renderAuthed(<InboxPanel />)
    expect(
      await screen.findByText("Nothing needs you right now.")
    ).toBeInTheDocument()
    expect(
      screen.queryByRole("button", { name: "Mark all read" })
    ).not.toBeInTheDocument()
    await user.click(screen.getByRole("combobox", { name: "Inbox view" }))
    await user.click(await screen.findByRole("option", { name: "Mentions" }))
    expect(
      await screen.findByText("No mentions or replies.")
    ).toBeInTheDocument()
    await user.click(screen.getByRole("combobox", { name: "Show" }))
    await user.click(await screen.findByRole("option", { name: "Done" }))
    expect(await screen.findByText("Nothing marked done.")).toBeInTheDocument()
    expect(api.calls("GET", "/inbox").at(-1)?.search).toContain("view=mentions")
    expect(api.calls("GET", "/inbox").at(-1)?.search).toContain("filter=done")
  })

  it("decides a datasource access request from its row", async () => {
    const api = serveInbox([
      inboxItem({
        seq: 6,
        type: "datasource_access.requested",
        reason: "datasource_access",
        target: { kind: "datasource_access", id: "ds1" },
        target_title: "CH",
      }),
    ])
    act(() => useInboxPanelStore.getState().show())
    const { user } = renderAuthed(<InboxPanel />)
    await user.click(await screen.findByRole("button", { name: "Grant" }))
    await user.click(screen.getByRole("button", { name: "Open to everyone" }))
    await waitFor(() =>
      expect(
        api.calls("POST", "/datasource-access-requests/ds1/grant")
      ).toHaveLength(1)
    )
  })

  it("reads a custom agent's wakes and links to the agent", async () => {
    serveInbox([
      inboxItem({
        seq: 7,
        type: "custom_agent.woke",
        reason: "custom_agent_wake",
        target: { kind: "custom_agent", id: "a1" },
        data: {
          name: "Checkout watcher",
          text: "Woke Checkout watcher: error_rate of checkout was 6.1, above 5",
        },
        excerpt: "Woke Checkout watcher: error_rate of checkout was 6.1, abo",
      }),
      inboxItem({
        seq: 6,
        type: "custom_agent.wake_refused",
        reason: "custom_agent_wake",
        target: { kind: "custom_agent", id: "a1" },
        data: {
          name: "Checkout watcher",
          text: "Did not wake Checkout watcher (the agent has used its monthly budget): schedule every 10m0s",
        },
      }),
    ])
    act(() => useInboxPanelStore.getState().show())
    renderAuthed(<InboxPanel />)
    expect(await screen.findByText("Checkout watcher")).toBeInTheDocument()
    expect(
      screen.getByText("error_rate of checkout was 6.1, above 5")
    ).toBeInTheDocument()
    expect(
      screen.getByText(
        "Checkout watcher (the agent has used its monthly budget)"
      )
    ).toBeInTheDocument()
    expect(screen.getByText("schedule every 10m0s")).toBeInTheDocument()
    expect(screen.getAllByText("Agent wake")).toHaveLength(2)
    expect(
      screen
        .getAllByRole("link")
        .filter((link) => link.getAttribute("href") === "/agents/custom/a1")
    ).toHaveLength(2)
  })

  it.each([
    [
      problem(403, "user_session_required"),
      "The inbox is for signed-in users.",
    ],
    [problem(500, "internal"), "Could not load the inbox"],
  ])("explains an inbox that cannot load", async (reply, text) => {
    serveApi({ "GET /inbox": reply })
    act(() => useInboxPanelStore.getState().show())
    renderAuthed(<InboxPanel />)
    expect(await screen.findByText(text)).toBeInTheDocument()
  })

  it("toasts a failed change", async () => {
    serveApi({
      "GET /inbox": { items: [mention], next_cursor: null, unread_count: 1 },
      "PUT /inbox/items/5": problem(500, "internal", "Boom."),
    })
    act(() => useInboxPanelStore.getState().show())
    const { user } = renderAuthed(<InboxPanel />)
    await user.click(
      await screen.findByRole("button", { name: "Mark as read" })
    )
    await waitFor(() => expect(toast.error).toHaveBeenCalledWith("Boom."))
    await user.click(screen.getByRole("button", { name: "Mark done" }))
    await waitFor(() => expect(toast.error).toHaveBeenCalledTimes(2))
  })
})

describe("live inbox toasts", () => {
  function Harness() {
    useLiveInboxToasts()
    useInboxLive()
    const count = useInboxCount()
    return <p>{count === null ? "loading" : `${count} unread`}</p>
  }

  it("toasts only items that arrive after the first load", async () => {
    let items = [inboxItem({ seq: 1, reason: "mention" })]
    serveApi({
      "GET /inbox": () => ({
        items,
        next_cursor: null,
        unread_count: items.length,
      }),
    })
    const { queryClient } = renderAuthed(<Harness />)
    expect(await screen.findByText("1 unread")).toBeInTheDocument()
    expect(toast).not.toHaveBeenCalled()

    items = [
      inboxItem({
        seq: 2,
        reason: "reply",
        type: "thread.replied",
        target_title: "Latency",
        data: { object: { kind: "dashboard", id: "d1" } },
      }),
      inboxItem({
        seq: 3,
        reason: "proposal",
        type: "proposal.opened",
        target_title: "Notes",
        target: { kind: "proposal", id: "p" },
      }),
      ...items,
    ]
    await act(() => queryClient.invalidateQueries())
    await waitFor(() => expect(toast).toHaveBeenCalledTimes(2))
    expect(vi.mocked(toast).mock.calls.map(([title]) => title)).toEqual([
      "Ada replied on Latency",
      "Ada proposed Notes",
    ])
  })

  it("sums up a burst of new items", async () => {
    let items = [inboxItem({ seq: 1, reason: "mention" })]
    serveApi({
      "GET /inbox": () => ({
        items,
        next_cursor: null,
        unread_count: items.length,
      }),
    })
    const { queryClient } = renderAuthed(<Harness />)
    expect(await screen.findByText("1 unread")).toBeInTheDocument()
    items = [2, 3, 4, 5].map((seq) => inboxItem({ seq, reason: "mention" }))
    await act(() => queryClient.invalidateQueries())
    await waitFor(() =>
      expect(toast).toHaveBeenCalledWith("4 new in Inbox", expect.anything())
    )
    expect(within(document.body).getByText("4 unread")).toBeInTheDocument()
  })
})
