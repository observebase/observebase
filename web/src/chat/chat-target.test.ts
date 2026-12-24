import { describe, expect, it } from "vitest"

import { chatTarget } from "./chat-target"

const chat = {
  id: "c1",
  visibility: "shared",
  subject: { kind: "dashboard", id: "d1" },
  dashboard_title: "Checkout",
} as const

describe("chatTarget", () => {
  it("opens a private chat on its own page, whatever it is about", () => {
    expect(chatTarget({ ...chat, visibility: "private" })).toEqual({
      kind: "chat",
      id: "c1",
    })
    expect(
      chatTarget({
        ...chat,
        visibility: "private",
        subject: { kind: "home", id: null },
      })
    ).toEqual({ kind: "chat", id: "c1" })
  })

  it("opens a dashboard's shared chat on the dashboard", () => {
    expect(chatTarget(chat)).toEqual({
      kind: "dashboard",
      id: "d1",
      title: "Checkout",
    })
    expect(chatTarget({ ...chat, dashboard_title: null })).toEqual({
      kind: "dashboard",
      id: "d1",
      title: undefined,
    })
  })

  it("opens an observation's shared chat on the observation", () => {
    expect(
      chatTarget({ ...chat, subject: { kind: "observation", id: "o1" } })
    ).toEqual({ kind: "observation", id: "o1" })
  })

  it("opens a custom agent's chat on its own page", () => {
    expect(
      chatTarget({ ...chat, subject: { kind: "agent", id: "a1" } })
    ).toEqual({ kind: "chat", id: "c1" })
  })

  it("opens a proposal's shared chat on the proposal", () => {
    expect(
      chatTarget({ ...chat, subject: { kind: "proposal", id: "p1" } })
    ).toEqual({ kind: "proposal", id: "p1" })
  })

  it("falls back to the chat page for a shared chat with no subject id", () => {
    expect(
      chatTarget({ ...chat, subject: { kind: "home", id: null } })
    ).toEqual({ kind: "chat", id: "c1" })
  })
})
