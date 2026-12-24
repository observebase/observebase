import { screen, waitFor } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { routes, request } from "@/test/thread-fixtures"
import { problem, renderApp } from "@/test/web-app"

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

describe("chat with a thread beside it", () => {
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
    expect(await screen.findByRole("heading", { name: "Thread" })).toBeVisible()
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
