import { describe, expect, it } from "vitest"
import type * as z from "zod/mini"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture, type Partially } from "@/test/api-fixtures"

import { ApiError } from "@/api/errors"

import { planRevise, planSend } from "./send-plan"
import type { Place } from "./delivery"
import {
  answersOutside,
  choosesResponder,
  deliveryOutcome,
  landingLabel,
  markOfResponder,
  observerResponder,
  placeholderFor,
  refOf,
  refusalText,
  responderGroups,
  responderOf,
  subjectParam,
  takesModel,
  waitingText,
} from "./responder"

type Item = z.output<typeof componentSchemas.AgentListItem>

function agent(
  id: string,
  kind: Item["kind"],
  name: string,
  extra: Partially<Item> = {}
) {
  return fixture(componentSchemas.AgentListItem, { id, kind, name, ...extra })
}

const observer = agent("o1", "builtin", "Observer")
const saved = agent("s1", "custom", "Checkout watcher")
const claude = agent("c1", "mcp", "Claude Code", {
  connected_at: "2026-12-02T12:00:00Z",
  owner: { kind: "user", id: "u1", name: "Ada" },
})
const bot = agent("b1", "service_account", "deploy-bot", { role: "editor" })
const incident = agent("a1", "a2a", "Incident bot", {
  role: "viewer",
  write_mode: "propose",
})

describe("responderGroups", () => {
  it("groups the agents in the order of the board and marks the default", () => {
    const groups = responderGroups([incident, bot, claude, observer], "o1")
    expect(groups.map((group) => group.label)).toEqual([
      "Built in",
      "Your connected agents",
      "Service accounts that take runs",
      "A2A agents",
    ])
    expect(groups[0]?.options[0]).toMatchObject({
      isDefault: true,
      detail: "Default",
    })
    expect(groups[1]?.options[0]?.detail).toBe("Connected 2 Dec")
    expect(groups[2]?.options[0]?.detail).toBe("Editor")
    expect(groups[3]?.options[0]?.detail).toBe("Viewer, proposes")
  })

  it("lists custom agents the server offers and leaves empty groups out", () => {
    const groups = responderGroups([claude, saved], null)
    expect(groups.map((group) => group.kind)).toEqual(["custom", "mcp"])
    expect(groups[0]?.label).toBe("Custom agents")
    expect(groups[0]?.options[0]?.isDefault).toBe(false)
  })

  it("leaves the detail empty when the agent has none", () => {
    const [group] = responderGroups(
      [
        agent("b2", "service_account", "x", { role: null }),
        agent("m2", "mcp", "y", { connected_at: null }),
      ],
      null
    )
    expect(group?.options[0]?.detail).toBe("")
    const a2a = responderGroups(
      [agent("a2", "a2a", "z", { role: "admin" })],
      null
    )
    expect(a2a[0]?.options[0]?.detail).toBe("Admin")
  })
})

describe("responder rules", () => {
  it("takes a model only for Observer and custom agents", () => {
    expect(takesModel(observerResponder)).toBe(true)
    expect(takesModel(responderOf(saved))).toBe(true)
    expect(takesModel(responderOf(claude))).toBe(false)
    expect(takesModel(null)).toBe(false)
  })

  it("answers outside for connected, service and A2A agents only", () => {
    expect(answersOutside(responderOf(claude))).toBe(true)
    expect(answersOutside(responderOf(bot))).toBe(true)
    expect(answersOutside(responderOf(incident))).toBe(true)
    expect(answersOutside(observerResponder)).toBe(false)
    expect(answersOutside(responderOf(saved))).toBe(false)
    expect(answersOutside(null)).toBe(false)
  })

  it("names a ref only for an agent with an id", () => {
    expect(refOf(observerResponder)).toBeNull()
    expect(refOf(responderOf(claude))).toEqual({ kind: "mcp", id: "c1" })
  })

  it("places the user's tint on a connected agent's mark", () => {
    expect(markOfResponder(responderOf(claude)).kind).toBe("claude-agent")
    expect(markOfResponder(responderOf(claude)).tint).not.toBeNull()
    expect(markOfResponder(observerResponder).kind).toBe("observebase-agent")
    expect(markOfResponder(responderOf(saved)).kind).toBe("custom-agent")
    expect(markOfResponder(responderOf(bot)).kind).toBe("key-agent")
    expect(markOfResponder(responderOf(incident)).kind).toBe("a2a-agent")
    expect(
      markOfResponder({ kind: "mcp", id: "x", name: "Codex", ownerId: null })
        .tint
    ).toBeNull()
  })

  it("asks the placeholder of an outside responder only", () => {
    const chat: Place = { kind: "chat", chatId: "c1" }
    const watcher = { kind: "custom", id: "a1", name: "Watcher" } as const
    const own = { ...watcher, ownerId: null }
    expect(placeholderFor(responderOf(claude), chat, false)).toBe(
      "Message Claude Code"
    )
    expect(placeholderFor(observerResponder, chat, false)).toBeNull()
    expect(placeholderFor(null, chat, false)).toBeNull()
    expect(placeholderFor(own, chat, true)).toBe("Message Watcher")
    expect(placeholderFor(own, { ...chat, threadId: "m1" }, true)).toBeNull()
  })

  it("picks a responder in private chats and the canvas ask only", () => {
    expect(choosesResponder({ kind: "chat", chatId: null })).toBe(true)
    expect(
      choosesResponder({ kind: "canvas", tool: "ask", chatId: null })
    ).toBe(true)
    expect(choosesResponder({ kind: "canvas", tool: "comment" })).toBe(false)
    expect(
      choosesResponder({
        kind: "thread",
        threadId: null,
        agent: null,
        agentOff: false,
      })
    ).toBe(false)
  })
})

describe("landingLabel", () => {
  it.each([
    [{ kind: "chat", chatId: null }, null],
    [{ kind: "chat", chatId: "c1" }, null],
    [{ kind: "chat", chatId: "c1", threadId: "t1" }, null],
    [
      { kind: "thread", threadId: null, agent: null, agentOff: false },
      "In a new thread",
    ],
    [{ kind: "thread", threadId: "t1", agent: null, agentOff: false }, null],
    [{ kind: "canvas", tool: "comment" }, "In a new thread"],
    [{ kind: "canvas", tool: "ask", chatId: null }, "In a new chat"],
    [{ kind: "canvas", tool: "ask", chatId: "c1" }, "In this chat"],
  ] as const)("says where %j lands", (place, text) => {
    expect(landingLabel(place)).toBe(text)
  })
})

describe("subjectParam", () => {
  it("names Home and the subjects the server knows", () => {
    expect(subjectParam(null)).toBe("home")
    expect(subjectParam({ kind: "dashboard", id: "d1" })).toBe("dashboard:d1")
    expect(subjectParam({ kind: "proposal", id: "p1" })).toBe("proposal:p1")
    expect(subjectParam({ kind: "annotation", id: "a1" })).toBeUndefined()
  })
})

describe("refusalText", () => {
  it.each([
    ["agent_not_supported", "That agent cannot answer here."],
    ["responder_not_allowed", "You cannot choose that agent here."],
    ["field_not_allowed", "That cannot be sent in this chat."],
  ])("says what %s means", (code, text) => {
    expect(refusalText(new ApiError(422, code, "refused"))).toBe(text)
  })

  it("leaves other problems to the caller", () => {
    expect(refusalText(new ApiError(422, "other", "refused"))).toBeNull()
    expect(
      refusalText(new ApiError(500, "agent_not_supported", "x"))
    ).toBeNull()
    expect(refusalText(new Error("x"))).toBeNull()
  })
})

describe("deliveryOutcome", () => {
  it("keeps waiting and unrun deliveries only", () => {
    expect(deliveryOutcome("run", "Observer", "r1")).toBeNull()
    expect(deliveryOutcome(null, "Observer", "r1")).toBeNull()
    expect(deliveryOutcome(undefined, "Observer", "r1")).toBeNull()
    expect(deliveryOutcome("waits_for_agent", "Claude Code", "r1")).toEqual({
      delivery: "waits_for_agent",
      agentName: "Claude Code",
      runId: "r1",
    })
    expect(deliveryOutcome("no_run", "Observer", null)?.delivery).toBe("no_run")
    expect(waitingText("Claude Code")).toBe(
      "Waiting for Claude Code to pick this up."
    )
  })
})

describe("where a send goes", () => {
  const delivery = { to: "agent", visibleTo: "me" } as const
  const draft = { body: "hi", clientId: "k1" }

  it("sends the pick on a new chat", () => {
    const plan = planSend({ kind: "chat", chatId: null }, null, delivery, {
      ...draft,
      outside: true,
      pick: { kind: "mcp", id: "c1" },
    })
    expect(plan).toMatchObject({
      via: "chat.turn",
      input: { agent: { kind: "mcp", id: "c1" } },
    })
  })

  it("sends no pick on an existing chat, where the responder is set", () => {
    const plan = planSend({ kind: "chat", chatId: "c1" }, null, delivery, {
      ...draft,
      pick: { kind: "mcp", id: "c1" },
    })
    expect(plan).toMatchObject({ via: "chat.turn" })
    expect(plan).not.toHaveProperty("input.agent")
  })

  it("posts to the chat when an outside agent answers", () => {
    const plan = planSend({ kind: "chat", chatId: "c1" }, null, delivery, {
      ...draft,
      outside: true,
    })
    expect(plan).toEqual({
      via: "chat.post",
      target: { chatId: "c1" },
      prompt: "hi",
      kind: "auto",
      clientId: "k1",
    })
  })

  it("opens a chat and posts to it when no agent can answer a new chat", () => {
    const home = planSend({ kind: "chat", chatId: null }, null, delivery, {
      ...draft,
      unrun: true,
    })
    expect(home).toMatchObject({
      via: "chat.post",
      target: { subject: { kind: "home" } },
      kind: "auto",
    })
    const about = planSend(
      { kind: "chat", chatId: null },
      { kind: "dashboard", id: "d1" },
      delivery,
      { ...draft, unrun: true }
    )
    expect(about).toMatchObject({
      via: "chat.post",
      target: { subject: { kind: "dashboard", id: "d1" } },
    })
  })

  it("answers in the thread of a chat on every route", () => {
    const place = { kind: "chat", chatId: "c1", threadId: "t1" } as const
    expect(planSend(place, null, delivery, draft)).toMatchObject({
      via: "chat.turn",
      input: { chatId: "c1", threadId: "t1" },
    })
    expect(
      planSend(place, null, delivery, { ...draft, queues: true })
    ).toMatchObject({ via: "chat.queue", chatId: "c1", threadId: "t1" })
    expect(
      planSend(place, null, delivery, { ...draft, outside: true })
    ).toMatchObject({
      via: "chat.post",
      target: { chatId: "c1" },
      threadId: "t1",
    })
  })

  it("keeps the thread when it revises", () => {
    const place = { kind: "chat", chatId: "c1", threadId: "t1" } as const
    const dashboard = { kind: "dashboard", id: "d1" } as const
    expect(planRevise(place, dashboard, "f1", "k1")).toMatchObject({
      via: "chat.turn",
      input: { kind: "revise", chatId: "c1", threadId: "t1" },
    })
  })

  it("keeps a note about an annotation on the observebase path", () => {
    const plan = planSend(
      { kind: "chat", chatId: null },
      { kind: "annotation", id: "a1" },
      delivery,
      { ...draft, unrun: true }
    )
    expect(plan).toMatchObject({ via: "chat.turn" })
  })

  const source = "https://grafana.example.com/d/abc"

  it("imports in the open chat", () => {
    const imported = planSend({ kind: "chat", chatId: "c1" }, null, delivery, {
      ...draft,
      body: source,
      command: "import",
    })
    expect(imported).toMatchObject({
      via: "chat.turn",
      input: { kind: "ask", chatId: "c1" },
      opens: "same",
    })
  })

  it("imports in a chat of its own when another agent answers here", () => {
    const imported = planSend({ kind: "chat", chatId: "c1" }, null, delivery, {
      ...draft,
      body: source,
      outside: true,
      command: "import",
    })
    expect(imported).toMatchObject({ via: "chat.turn", opens: "chat" })
    expect(imported).not.toHaveProperty("input.chatId")
  })

  it("asks for a link or JSON when an import has neither", () => {
    const imported = planSend({ kind: "chat", chatId: "c1" }, null, delivery, {
      ...draft,
      body: "not a dashboard",
      command: "import",
    })
    expect(imported).toEqual({
      error: "Paste the link of a Grafana dashboard, or its JSON.",
    })
  })

  it("sends no pick with an import", () => {
    const pick = { kind: "mcp", id: "c1" } as const
    const imported = planSend({ kind: "chat", chatId: null }, null, delivery, {
      ...draft,
      command: "import",
      pick,
    })
    expect(imported).not.toHaveProperty("input.agent")
  })
})
