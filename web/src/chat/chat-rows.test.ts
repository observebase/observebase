import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"

import {
  chatToAutoOpen,
  newestChat,
  participantMark,
  threadsText,
} from "./chat-rows"
import type { Chat } from "./chats-queries"

type Participant = Chat["participants"][number]

function participant(patch: Partial<Participant>): Participant {
  return {
    kind: "user",
    id: "u1",
    name: "Priya",
    agent_kind: null,
    client: null,
    ...patch,
  }
}

describe("threadsText", () => {
  it.each([
    [{ total: 4, running: 1, open: 3, resolved: 1 }, "4 · 1 running"],
    [{ total: 1, running: 1, open: 1, resolved: 0 }, "1 · running"],
    [{ total: 3, running: 0, open: 1, resolved: 2 }, "3 · 1 open"],
    [{ total: 1, running: 0, open: 0, resolved: 1 }, "1 · resolved"],
    [{ total: 3, running: 0, open: 0, resolved: 3 }, "3 · resolved"],
    [{ total: 2, running: 0, open: 2, resolved: 0 }, "2 · 2 open"],
    [{ total: 0, running: 0, open: 0, resolved: 0 }, "0"],
  ])("writes %j as %s", (threads, text) => {
    expect(threadsText(threads)).toBe(text)
  })
})

describe("participantMark", () => {
  it("tints a user by their id and writes their initials", () => {
    const mark = participantMark(participant({ id: "u1", name: "Priya Rao" }))
    expect(mark).toMatchObject({ kind: "person", text: "PR" })
    expect(mark.tint).not.toBeNull()
    expect(
      participantMark(participant({ id: "u1", name: "Priya Rao" }))
    ).toEqual(mark)
  })

  it.each([
    ["builtin", "observebase-agent"],
    ["custom", "custom-agent"],
    ["service_account", "key-agent"],
    ["a2a", "a2a-agent"],
    ["mcp", "client-agent"],
  ] as const)("marks a %s agent as %s", (agentKind, kind) => {
    const mark = participantMark(
      participant({
        kind: "agent",
        id: "a1",
        name: "Checkout watcher",
        agent_kind: agentKind,
        client: agentKind === "mcp" ? "Cursor" : null,
      })
    )
    expect(mark.kind).toBe(kind)
  })

  it("marks a connected Claude client with the Claude burst", () => {
    expect(
      participantMark(
        participant({
          kind: "agent",
          id: "a1",
          name: "Claude Code",
          agent_kind: "mcp",
          client: "Claude Code",
        })
      ).kind
    ).toBe("claude-agent")
  })

  it("marks a service account key by its own kind", () => {
    expect(
      participantMark(participant({ kind: "service_account", name: "ci" })).kind
    ).toBe("key-agent")
  })

  it("marks an agent that no longer exists as a custom agent", () => {
    expect(
      participantMark(
        participant({ kind: "agent", id: null, name: "Gone", agent_kind: null })
      )
    ).toMatchObject({ kind: "custom-agent", text: "GO" })
  })
})

describe("newestChat", () => {
  function chatAt(id: string, lastTurnAt: string, pinned: boolean): Chat {
    return fixture(componentSchemas.Chat, {
      id,
      last_turn_at: lastTurnAt,
      pinned_at: pinned ? "2026-11-01T00:00:00Z" : null,
    })
  }

  it("takes the chat with the newest last message, whatever is pinned", () => {
    const chats = [
      chatAt("pinned-old", "2026-11-20T09:00:00Z", true),
      chatAt("newest", "2026-11-25T09:00:00Z", false),
      chatAt("middle", "2026-11-22T09:00:00Z", false),
    ]
    expect(newestChat(chats)?.id).toBe("newest")
  })

  it("has none when there are no chats", () => {
    expect(newestChat([])).toBeUndefined()
  })
})

describe("chatToAutoOpen", () => {
  it.each([
    [undefined, "c1", false, "c1"],
    [undefined, "c1", true, undefined],
    [undefined, undefined, false, undefined],
    ["c2", "c1", false, undefined],
    ["new", "c1", false, undefined],
  ])(
    "opens %s with newest %s and drafting %s as %s",
    (open, newest, drafting, want) => {
      expect(chatToAutoOpen(open, newest, drafting)).toBe(want)
    }
  )
})
