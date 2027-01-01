import { act, screen, waitFor, within } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { useSidebarStore } from "@/shell/sidebar-store"
import { chatMessages } from "@/test/chat-messages"
import { screenWidth } from "@/test/screen-width"
import { routes, request, root } from "@/test/thread-fixtures"
import type { SentRequest } from "@/test/signed-in"
import { problem, renderApp } from "@/test/web-app"
import { pickAction } from "@/test/menus"

import { useThreadLayout } from "./thread-layout"

function card(kind: string, id: string, title: string, links: string[][] = []) {
  return {
    kind,
    id,
    parent_id: null,
    title,
    text: "",
    links: links.map(([linkKind, linkId]) => ({
      kind: linkKind,
      id: linkId,
      parent_id: null,
    })),
    state: { name: "active", allowed_actions: [] },
  }
}

const discussed = "0b0e5c9e-1111-4a6b-8c7d-9e0f1a2b3c4d"

const title = "payment timed out after its 13:40 deploy"

function sidebarWidth(): string {
  return screen.getByRole("navigation", { name: "Main" }).style.width
}

afterEach(() => {
  vi.unstubAllGlobals()
  vi.restoreAllMocks()
  useSidebarStore.setState(useSidebarStore.getInitialState())
  useThreadLayout.setState(useThreadLayout.getInitialState())
  localStorage.clear()
})

describe("chat with a thread beside it", () => {
  it("folds the sidebar only while the thread has no other room, and never saves that", async () => {
    vi.stubGlobal("innerWidth", 1220)
    screenWidth(1220)
    useSidebarStore.setState({ width: 320 })
    const { user } = renderApp("/chats/c1", { routes: routes(request()) })
    const line = await screen.findByRole("link", { name: /^Open thread:/ })
    expect(sidebarWidth()).toBe("320px")
    await user.click(line)
    expect(
      await screen.findByRole("complementary", { name: title })
    ).toBeVisible()
    expect(line).toBeVisible()
    expect(sidebarWidth()).toBe("0px")
    expect(useSidebarStore.getState().collapsed).toBe(false)
    expect(localStorage.getItem("observebase-sidebar-collapsed")).toBeNull()
    await user.click(screen.getByRole("button", { name: "Close thread" }))
    await waitFor(() => expect(sidebarWidth()).toBe("320px"))
    expect(line).toHaveFocus()
  })

  it("keeps the sidebar open when it is opened beside a thread, which then takes the chat's place", async () => {
    vi.stubGlobal("innerWidth", 1220)
    screenWidth(1220)
    useSidebarStore.setState({ width: 320 })
    const { user } = renderApp("/chats/c1/t/m1", { routes: routes(request()) })
    expect(
      await screen.findByRole("complementary", { name: title })
    ).toBeVisible()
    expect(sidebarWidth()).toBe("0px")
    await user.click(screen.getByRole("button", { name: "Expand sidebar" }))
    await waitFor(() => expect(sidebarWidth()).toBe("320px"))
    expect(screen.queryByRole("complementary", { name: title })).toBeNull()
    expect(
      await screen.findByRole("heading", { name: title, level: 1 })
    ).toBeVisible()
  })

  it("leaves the sidebar open when everything fits", async () => {
    vi.stubGlobal("innerWidth", 1440)
    screenWidth(1440)
    renderApp("/chats/c1/t/m1", { routes: routes(request()) })
    expect(
      await screen.findByRole("complementary", { name: title })
    ).toBeVisible()
    expect(sidebarWidth()).toBe("248px")
  })

  it("puts a thread opened after a trace between the chat and that trace", async () => {
    vi.stubGlobal("innerWidth", 1728)
    screenWidth(1728)
    const { user, router } = renderApp("/chats/c1?run=r1", {
      routes: routes(request()),
    })
    const trace = await screen.findByRole("complementary", { name: /^Run:/ })
    await user.click(await screen.findByRole("link", { name: /^Open thread:/ }))
    const thread = await screen.findByRole("complementary", { name: title })
    expect(thread).toBeVisible()
    expect(thread).toHaveClass("order-3")
    expect(trace).toBeVisible()
    expect(trace).toHaveClass("order-5")
    await user.click(screen.getByRole("button", { name: "Close thread" }))
    await waitFor(() =>
      expect(router.state.location.href).toBe("/chats/c1?run=r1")
    )
    expect(trace).toBeVisible()
  })

  it("closes the trace for the thread when only one of them fits", async () => {
    vi.stubGlobal("innerWidth", 1220)
    screenWidth(1220)
    const { user } = renderApp("/chats/c1?run=r1", {
      routes: routes(request()),
    })
    await screen.findByRole("complementary", { name: /^Run:/ })
    await user.click(await screen.findByRole("link", { name: /^Open thread:/ }))
    expect(
      await screen.findByRole("complementary", { name: title })
    ).toBeVisible()
    expect(screen.queryByRole("complementary", { name: /^Run:/ })).toBeNull()
  })

  it("keeps the thread that was opened last when the window gets too small for both", async () => {
    vi.stubGlobal("innerWidth", 1728)
    screenWidth(1728)
    const { user } = renderApp("/chats/c1?run=r1", {
      routes: routes(request()),
    })
    await screen.findByRole("complementary", { name: /^Run:/ })
    await user.click(await screen.findByRole("link", { name: /^Open thread:/ }))
    await screen.findByRole("complementary", { name: title })
    vi.restoreAllMocks()
    vi.stubGlobal("innerWidth", 1220)
    screenWidth(1220)
    act(() => void window.dispatchEvent(new Event("resize")))
    await waitFor(() =>
      expect(screen.queryByRole("complementary", { name: /^Run:/ })).toBeNull()
    )
    expect(screen.getByRole("complementary", { name: title })).toBeVisible()
  })

  it("shows the thread when it moves to the chat's place while a trace is open", async () => {
    vi.stubGlobal("innerWidth", 1728)
    screenWidth(1728)
    const { user } = renderApp("/chats/c1/t/m1?run=r1", {
      routes: routes(request()),
    })
    await screen.findByRole("complementary", { name: /^Run:/ })
    const thread = await screen.findByRole("complementary", { name: title })
    await pickAction(user, "Open in same pane", "Thread menu", thread)
    expect(
      await screen.findByRole("heading", { level: 1, name: title })
    ).toBeVisible()
  })

  it("goes from one open run to another", async () => {
    const run = { ...root(), kind: "run", thread: null }
    const { user, router } = renderApp("/chats/c1?run=r1", {
      routes: {
        ...routes(request()),
        "GET /runs/r2": { request: request({ id: "r2" }) },
        "GET /chats/c1/messages": () =>
          chatMessages([
            { ...run, id: "m8" },
            { ...run, id: "m9", run: { ...run.run!, id: "r2" } },
          ]),
      },
    })
    await screen.findByRole("complementary", { name: /^Run:/ })
    await waitFor(() =>
      expect(document.querySelector('[data-trace-line="r2"]')).not.toBeNull()
    )
    await user.click(
      document.querySelector<HTMLElement>('[data-trace-line="r2"]')!
    )
    await waitFor(() =>
      expect(router.state.location.href).toBe("/chats/c1?run=r2")
    )
    expect(
      await screen.findByRole("complementary", { name: /^Run:/ })
    ).toBeVisible()
    expect(router.state.location.href).toBe("/chats/c1?run=r2")
  })

  it("lights and focuses the thread's own line of a run that the chat shows too", async () => {
    vi.stubGlobal("innerWidth", 1220)
    screenWidth(1220)
    const answered = {
      ...root(),
      kind: "run",
      actor: { ...root().actor, kind: "agent" as const, label: "Observer" },
    }
    const { user } = renderApp("/chats/c1/t/m1", {
      routes: {
        ...routes(request()),
        "GET /chats/c1/messages": ({ search }: SentRequest) =>
          chatMessages(search.get("thread_id") === null ? [answered] : []),
      },
    })
    const lines = () => [
      ...document.querySelectorAll<HTMLElement>('[data-trace-line="r1"]'),
    ]
    await waitFor(() => expect(lines()).toHaveLength(2))
    const [inChat, inThread] = lines()
    await user.click(inThread!)
    await screen.findByRole("complementary", { name: /^Run:/ })
    expect(inThread).toHaveAttribute("aria-current", "true")
    expect(inChat).not.toHaveAttribute("aria-current")
    await user.click(screen.getByRole("button", { name: title }))
    await waitFor(() => expect(inThread).toHaveFocus())
  })

  it("puts the thread in the place of the chat in a narrow window, with a way back", async () => {
    vi.stubGlobal("innerWidth", 910)
    const { user, router } = renderApp("/chats/c1/t/m1", {
      routes: routes(request()),
    })
    expect(
      await screen.findByRole("heading", { level: 1, name: title })
    ).toBeVisible()
    expect(screen.queryByRole("link", { name: /^Open thread:/ })).toBeNull()
    await user.click(
      screen.getByRole("link", { name: "Back to Checkout incident" })
    )
    expect(
      await screen.findByRole("link", { name: /^Open thread:/ })
    ).toBeVisible()
    expect(router.state.location.pathname).toBe("/chats/c1")
  })

  it("moves an open thread between a split pane and the chat's place, with the reply and the focus", async () => {
    vi.stubGlobal("innerWidth", 1220)
    screenWidth(1220)
    useSidebarStore.setState({ width: 320 })
    const { user, router } = renderApp("/chats/c1/t/m1", {
      routes: routes(request()),
    })
    const pane = await screen.findByRole("complementary", { name: title })
    const reply = await within(pane).findByRole("textbox", { name: "Message" })
    await user.type(reply, "Check the pool size")
    expect(sidebarWidth()).toBe("0px")

    await pickAction(user, "Open in same pane", "Thread menu", pane)
    const menu = screen.getByRole("button", { name: "Thread menu" })
    await waitFor(() => expect(menu).toHaveFocus())
    expect(screen.queryByRole("complementary", { name: title })).toBeNull()
    expect(screen.queryByRole("link", { name: /^Open thread:/ })).toBeNull()
    expect(screen.queryByRole("button", { name: "Close thread" })).toBeNull()
    expect(
      screen.getByRole("link", { name: "Back to Checkout incident" })
    ).toBeVisible()
    expect(screen.getByRole("textbox", { name: "Message" })).toHaveValue(
      "Check the pool size"
    )
    expect(sidebarWidth()).toBe("320px")
    expect(router.state.location.href).toBe("/chats/c1/t/m1")

    await pickAction(user, "Open in split pane", "Thread menu")
    const again = screen.getByRole("complementary", { name: title })
    await waitFor(() =>
      expect(
        within(again).getByRole("button", { name: "Thread menu" })
      ).toHaveFocus()
    )
    expect(within(again).getByRole("textbox", { name: "Message" })).toHaveValue(
      "Check the pool size"
    )
    expect(
      await screen.findByRole("link", { name: /^Open thread:/ })
    ).toBeVisible()
    expect(router.state.location.href).toBe("/chats/c1/t/m1")
  })

  it("opens the next thread the way the person chose", async () => {
    vi.stubGlobal("innerWidth", 1440)
    screenWidth(1440)
    const { user } = renderApp("/chats/c1/t/m1", { routes: routes(request()) })
    await pickAction(user, "Open in same pane", "Thread menu")
    await user.click(
      screen.getByRole("link", { name: "Back to Checkout incident" })
    )
    await user.click(await screen.findByRole("link", { name: /^Open thread:/ }))
    expect(
      await screen.findByRole("heading", { level: 1, name: title })
    ).toBeVisible()
    expect(screen.queryByRole("complementary", { name: title })).toBeNull()
  })

  it.each(["split", "same"] as const)(
    "hides the switch in a narrow window and keeps the choice of %s",
    async (layout) => {
      vi.stubGlobal("innerWidth", 910)
      useThreadLayout.getState().setLayout(layout)
      const saved = localStorage.getItem("observebase-thread-layout")
      renderApp("/chats/c1/t/m1", { routes: routes(request()) })
      expect(
        await screen.findByRole("heading", { level: 1, name: title })
      ).toBeVisible()
      expect(screen.queryByRole("button", { name: "Thread menu" })).toBeNull()
      expect(useThreadLayout.getState().layout).toBe(layout)
      expect(localStorage.getItem("observebase-thread-layout")).toBe(saved)
    }
  )

  it("has no switch on a thread opened as a page", async () => {
    vi.stubGlobal("innerWidth", 1440)
    renderApp("/chats/c1/t/m1?view=page", { routes: routes(request()) })
    expect(
      await screen.findByRole("heading", { level: 1, name: title })
    ).toBeVisible()
    expect(screen.queryByRole("button", { name: "Thread menu" })).toBeNull()
  })

  it("fills the page with the thread on a phone", async () => {
    vi.stubGlobal("innerWidth", 390)
    screenWidth(390)
    renderApp("/chats/c1/t/m1", { routes: routes(request()) })
    expect(
      await screen.findByRole("link", { name: "Back to Checkout incident" })
    ).toBeInTheDocument()
    expect(screen.queryByRole("link", { name: /^Open thread:/ })).toBeNull()
    expect(screen.queryByRole("complementary", { name: title })).toBeNull()
  })

  it("keeps the chat mounted when the thread opens and closes", async () => {
    const { user, router } = renderApp("/chats/c1", {
      routes: routes(request()),
    })
    const card = await screen.findByRole("link", {
      name: /^Open thread:/,
    })
    const row = card.closest("article")
    expect(row).not.toBeNull()
    await user.click(card)
    expect(
      await screen.findByRole("heading", { level: 2, name: title })
    ).toBeVisible()
    expect(router.state.location.pathname).toBe("/chats/c1/t/m1")
    expect(row?.isConnected).toBe(true)
    await user.click(screen.getByRole("button", { name: "Close thread" }))
    await waitFor(() =>
      expect(router.state.location.pathname).toBe("/chats/c1")
    )
    expect(row?.isConnected).toBe(true)
  })

  it("leaves the chat for the page placement of the thread", async () => {
    renderApp("/chats/c1/t/m1?view=page", { routes: routes(request()) })
    expect(
      await screen.findByRole("heading", {
        level: 1,
        name: "payment timed out after its 13:40 deploy",
      })
    ).toBeVisible()
    expect(screen.queryByRole("link", { name: /^Open thread:/ })).toBeNull()
  })

  it("names a custom agent's runs after the agent", async () => {
    renderApp("/chats/c1/t/m1", {
      routes: {
        ...routes(request()),
        "GET /chats/c1": problem(404, "not_found"),
        "GET /objects/chat/card": card("chat", "c1", "Discussion", [
          ["custom_agent", "a1"],
          ["thread", "m1"],
        ]),
        "GET /objects/custom_agent/card": card(
          "custom_agent",
          "a1",
          "Night watch"
        ),
      },
    })
    await waitFor(() =>
      expect(document.title).toBe("Night watch - Observebase")
    )
    expect(
      await screen.findByText("Night watch", {
        selector: 'span[aria-current="page"]',
      })
    ).toBeVisible()
    expect(screen.queryByText("Chat not found")).toBeNull()
  })

  it("still says a chat the reader cannot see is not found", async () => {
    renderApp("/chats/c9", {
      routes: {
        ...routes(request()),
        "GET /chats/c9": problem(404, "not_found"),
        "GET /chats/c9/messages": problem(404, "not_found"),
        "GET /objects/chat/card": problem(404, "not_found"),
      },
    })
    await waitFor(() =>
      expect(document.title).toBe("Chat not found - Observebase")
    )
    expect(
      await screen.findByText("Chat not found", {
        selector: 'span[aria-current="page"]',
      })
    ).toBeVisible()
  })
})

describe("a link to a discussion", () => {
  function serveDiscussion(kind: "dashboard" | "observation" | "proposal") {
    return routes(request(), {
      "GET /chats/c1": problem(404, "not_found"),
      "GET /objects/chat/card": card("chat", "c1", "Discussion", [
        [kind, discussed],
      ]),
      [`GET /objects/${kind}/card`]: card(kind, discussed, "Checkout"),
    })
  }

  it.each([
    [
      "dashboard",
      "/chats/c1/t/m1",
      `/d/${discussed}`,
      { tab: "discussion", thread: "m1" },
    ],
    ["dashboard", "/chats/c1", `/d/${discussed}`, { tab: "discussion" }],
    ["observation", "/chats/c1/t/m1", `/o/${discussed}`, { thread: "m1" }],
    ["proposal", "/chats/c1", `/proposals/${discussed}`, {}],
  ] as const)("opens the %s for %s", async (kind, from, pathname, search) => {
    const { router } = renderApp(from, { routes: serveDiscussion(kind) })
    await waitFor(() => expect(router.state.location.pathname).toBe(pathname))
    expect(router.state.location.search).toMatchObject(search)
  })

  it("stays on the chat when the link names a run to show", async () => {
    const { router } = renderApp("/chats/c1?run=r1", {
      routes: serveDiscussion("dashboard"),
    })
    expect(
      await screen.findByRole("complementary", { name: /^Run:/ })
    ).toBeVisible()
    expect(router.state.location.href).toBe("/chats/c1?run=r1")
  })

  it("still shows a thread on its own page when the link asks for that", async () => {
    const { router } = renderApp("/chats/c1/t/m1?view=page", {
      routes: serveDiscussion("dashboard"),
    })
    expect(
      await screen.findByRole("heading", { name: title, level: 1 })
    ).toBeVisible()
    expect(router.state.location.pathname).toBe("/chats/c1/t/m1")
  })
})
