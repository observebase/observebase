import { useState } from "react"
import { screen } from "@testing-library/react"
import { afterEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { useHistoryPanel } from "./history-store"
import { PhoneHeaderHostContext } from "@/shell/phone-header"
import { fixture } from "@/test/api-fixtures"
import { ActionsHost, fakeApi, renderSignedIn } from "@/test/signed-in"

import { NewChatHeader, ChatHeader } from "./chat-header"

function screenWidth(width: number) {
  const real = window.matchMedia.bind(window)
  vi.spyOn(window, "matchMedia").mockImplementation((query) => {
    const max = /max-width:\s*(\d+)px/.exec(query)
    return Object.defineProperty(real(query), "matches", {
      value: max === null ? false : width <= Number(max[1]),
    })
  })
}

function PhoneHost() {
  const [host, setHost] = useState<HTMLElement | null>(null)
  return (
    <PhoneHeaderHostContext value={host}>
      <div ref={setHost} />
      <ChatHeader chatId="c1" />
    </PhoneHeaderHostContext>
  )
}

afterEach(() => {
  vi.restoreAllMocks()
  useHistoryPanel.setState({ open: false })
})

describe("ChatHeader on a phone", () => {
  it("opens the chat history from the header", async () => {
    screenWidth(400)
    fakeApi({
      "GET /chats/c1": fixture(componentSchemas.ChatDetail, { turns: [] }),
    })
    const { user } = await renderSignedIn(<PhoneHost />)
    const history = await screen.findByRole("button", { name: "History" })
    expect(history).toHaveAttribute("aria-expanded", "false")
    await user.click(history)
    expect(useHistoryPanel.getState().open).toBe(true)
  })
})

describe("the visibility badge", () => {
  it("reads Private on a new chat, titled with who can read it", async () => {
    fakeApi({})
    await renderSignedIn(
      <ActionsHost>
        <NewChatHeader />
      </ActionsHost>
    )
    const badge = await screen.findByText("Private")
    expect(badge).toBeVisible()
    expect(badge.closest("[title]")).toHaveAttribute(
      "title",
      "Only you and Superusers"
    )
    expect(badge.parentElement).toHaveTextContent(/^Private$/)
    expect(screen.queryByText(/Admins can read/)).toBeNull()
  })

  it("links to the dashboard a chat is about", async () => {
    fakeApi({
      "GET /chats/c1": fixture(componentSchemas.ChatDetail, {
        chat: fixture(componentSchemas.Chat, {
          id: "c1",
          visibility: "private",
          subject: { kind: "dashboard", id: "d1" },
          dashboard_id: "d1",
          dashboard_title: "Checkout",
        }),
        turns: [],
      }),
    })
    await renderSignedIn(
      <ActionsHost>
        <ChatHeader chatId="c1" />
      </ActionsHost>
    )
    expect(
      await screen.findByRole("link", { name: "Checkout" })
    ).toHaveAttribute("href", "/d/d1/checkout")
  })

  it("reads Private on your own chat", async () => {
    fakeApi({
      "GET /chats/c1": fixture(componentSchemas.ChatDetail, {
        chat: fixture(componentSchemas.Chat, {
          id: "c1",
          visibility: "private",
          read_only: false,
        }),
        turns: [],
      }),
    })
    await renderSignedIn(
      <ActionsHost>
        <ChatHeader chatId="c1" />
      </ActionsHost>
    )
    expect(await screen.findByText("Private")).toBeVisible()
  })

  it("names the owner when a Superuser reads another user's chat", async () => {
    fakeApi({
      "GET /chats/c1": fixture(componentSchemas.ChatDetail, {
        chat: fixture(componentSchemas.Chat, {
          id: "c1",
          visibility: "private",
          read_only: true,
          owner: { kind: "user", name: "Grace" },
        }),
        turns: [],
      }),
    })
    await renderSignedIn(
      <ActionsHost>
        <ChatHeader chatId="c1" />
      </ActionsHost>
    )
    expect(await screen.findByText("Only Grace")).toBeVisible()
    expect(screen.queryByText("Private")).toBeNull()
  })
})
