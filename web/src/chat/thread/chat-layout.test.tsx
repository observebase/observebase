import { screen, waitFor, within } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { useSidebarStore } from "@/shell/sidebar-store"
import { screenWidth } from "@/test/screen-width"
import { routes, request } from "@/test/thread-fixtures"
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
    expect(sidebarWidth()).toBe("52px")
    expect(useSidebarStore.getState().collapsed).toBe(false)
    expect(localStorage.getItem("observebase-sidebar-collapsed")).toBeNull()
    await user.click(screen.getByRole("button", { name: "Close thread" }))
    await waitFor(() => expect(sidebarWidth()).toBe("320px"))
    expect(line).toHaveFocus()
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

  it("puts the thread in the place of the chat in a narrow window, with a way back", async () => {
    vi.stubGlobal("innerWidth", 940)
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
    expect(sidebarWidth()).toBe("52px")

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
      vi.stubGlobal("innerWidth", 940)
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

  it("names a dashboard's chat after its dashboard", async () => {
    renderApp("/chats/c1/t/m1", {
      routes: {
        ...routes(request()),
        "GET /chats/c1": problem(404, "not_found"),
        "GET /objects/chat/card": card("chat", "c1", "Discussion", [
          ["dashboard", "d1"],
          ["thread", "m1"],
        ]),
        "GET /objects/dashboard/card": card("dashboard", "d1", "Checkout"),
      },
    })
    await waitFor(() => expect(document.title).toBe("Checkout - Observebase"))
    expect(
      await screen.findByText("Checkout", {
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
