import { describe, expect, it } from "vitest"

import { chatPanelOpen, chatPanelPatch, validChatOrigin } from "./chat-origin"

const chat = "7a1b2c3d-4e5f-4a6b-8c7d-9e0f1a2b3c4d"
const message = "0b1c2d3e-4f5a-4b6c-8d7e-9f0a1b2c3d4e"

describe("validChatOrigin", () => {
  it("keeps a chat and a message that are ids", () => {
    expect(validChatOrigin({ chat, message })).toEqual({ chat, message })
  })

  it("drops a chat that is not an id, and the message with it", () => {
    expect(validChatOrigin({ chat: "c1", message })).toEqual({
      chat: undefined,
      message: undefined,
    })
    expect(validChatOrigin({})).toEqual({
      chat: undefined,
      message: undefined,
    })
  })

  it("drops a message that is not an id", () => {
    expect(validChatOrigin({ chat, message: "<b>" })).toEqual({
      chat,
      message: undefined,
    })
  })

  it("keeps an open thread only with its chat", () => {
    expect(validChatOrigin({ chat, thread: message }).thread).toBe(message)
    expect(validChatOrigin({ thread: message }).thread).toBeUndefined()
    expect(chatPanelPatch({ chat, thread: message }, false)).toEqual({
      chat_panel: "closed",
      thread: undefined,
    })
  })

  it("keeps the chat panel open or closed only against its default", () => {
    expect(validChatOrigin({ chat_panel: "open" }).chat_panel).toBe("open")
    expect(validChatOrigin({ chat_panel: "closed" }).chat_panel).toBeUndefined()
    expect(validChatOrigin({ chat, chat_panel: "closed" }).chat_panel).toBe(
      "closed"
    )
    expect(
      validChatOrigin({ chat, chat_panel: "open" }).chat_panel
    ).toBeUndefined()
  })
})

describe("chat panel", () => {
  it("opens with a chat unless closed, and without one only when asked", () => {
    expect(chatPanelOpen({})).toBe(false)
    expect(chatPanelOpen({ chat_panel: "open" })).toBe(true)
    expect(chatPanelOpen({ chat })).toBe(true)
    expect(chatPanelOpen({ chat, chat_panel: "closed" })).toBe(false)
    expect(chatPanelPatch({}, true)).toEqual({ chat_panel: "open" })
    expect(chatPanelPatch({ chat_panel: "open" }, false)).toEqual({
      chat_panel: undefined,
    })
    expect(chatPanelPatch({ chat }, false)).toEqual({ chat_panel: "closed" })
  })
})
