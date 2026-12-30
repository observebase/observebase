import { describe, expect, it } from "vitest"

import { composerOffers } from "./composer-rules"
import type { Place } from "./delivery"

const privateChats: [string, Place][] = [
  ["a new chat", { kind: "chat", chatId: null }],
  ["an open chat", { kind: "chat", chatId: "c1" }],
  ["a private thread", { kind: "chat", chatId: "c1", threadId: "t1" }],
  [
    "a chat with a custom agent",
    { kind: "chat", chatId: "c1", ownChatWith: "a1" },
  ],
  ["an ask on a panel", { kind: "canvas", tool: "ask", chatId: "c1" }],
]

const discussions: [string, Place][] = [
  [
    "a discussion thread",
    { kind: "thread", threadId: "t1", agent: null, agentOff: false },
  ],
  ["a comment on a panel", { kind: "canvas", tool: "comment" }],
]

describe("what a composer offers", () => {
  it.each(privateChats)("is the same for every private chat: %s", (_, place) =>
    expect(composerOffers(place)).toEqual({
      writesTo: "agent",
      otherAgents: true,
      modelChoice: true,
      savedPrompts: true,
      thingsAndTimes: true,
      mentions: false,
      emptySendExplains: true,
    })
  )

  it.each(discussions)("is the same wherever people read it: %s", (_, place) =>
    expect(composerOffers(place)).toEqual({
      writesTo: "people",
      otherAgents: true,
      modelChoice: true,
      savedPrompts: false,
      thingsAndTimes: true,
      mentions: true,
      emptySendExplains: false,
    })
  )

  it("offers only the text when it describes an agent", () => {
    expect(composerOffers({ kind: "studio" })).toEqual({
      writesTo: "agent",
      otherAgents: false,
      modelChoice: false,
      savedPrompts: false,
      thingsAndTimes: false,
      mentions: false,
      emptySendExplains: true,
    })
  })
})
