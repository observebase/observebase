import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"

import {
  asksAtFirst,
  asksBlocked,
  threadAgentIn,
  type CommentAsk,
} from "./comment-ask"
import { ungated } from "./delivery"
import { observerResponder } from "./responder"
import { askedBody } from "./use-composer"

function agent(
  id: string,
  kind: "builtin" | "custom" | "mcp" | "service_account" | "a2a",
  extra: { grant_id?: string; service_account_id?: string } = {}
) {
  return fixture(componentSchemas.AgentListItem, {
    id,
    kind,
    name: `Agent ${id}`,
    ...extra,
  })
}

function ask(on: boolean, token: string | null): CommentAsk {
  return {
    state: "ready",
    shown: true,
    ticked: on,
    tickable: true,
    on,
    waiting: false,
    setTicked: () => undefined,
    current: observerResponder,
    retry: () => undefined,
    token,
  }
}

describe("threadAgentIn", () => {
  type FollowedKind = "builtin" | "custom" | "mcp" | "service_account" | "a2a"
  const agents = [
    agent("o1", "builtin"),
    agent("c1", "mcp", { grant_id: "g1" }),
    agent("b1", "service_account", { service_account_id: "k1" }),
    agent("a1", "a2a"),
    agent("s1", "custom"),
  ]

  it("finds the agent a thread follows by its kind and id", () => {
    function follows(kind: FollowedKind, id: string | null) {
      const thread = { id: "t1", agent: { kind, id }, agentOff: false }
      return threadAgentIn(agents, thread)?.id
    }
    expect(follows("builtin", null)).toBe("o1")
    expect(follows("mcp", "g1")).toBe("c1")
    expect(follows("service_account", "k1")).toBe("b1")
    expect(follows("a2a", "a1")).toBe("a1")
    expect(follows("custom", "s1")).toBe("s1")
    expect(follows("mcp", "other")).toBeUndefined()
  })

  it("follows nothing when the thread has no agent", () => {
    expect(threadAgentIn(agents, null)).toBeNull()
    const quiet = { id: "t1", agent: null, agentOff: false }
    expect(threadAgentIn(agents, quiet)).toBeNull()
  })
})

describe("askedBody", () => {
  it("adds the agent when asking and the text names no agent", () => {
    expect(askedBody("Why?", ask(true, "@observer"))).toBe("Why? @observer")
  })

  it("leaves a body that already asks an agent", () => {
    expect(askedBody("Why @observer?", ask(true, "@[A](mcp:g1)"))).toBe(
      "Why @observer?"
    )
  })

  it("adds nothing when unticked, empty or without a token", () => {
    expect(askedBody("Why?", ask(false, "@observer"))).toBe("Why?")
    expect(askedBody("", ask(true, "@observer"))).toBe("")
    expect(askedBody("Why?", ask(true, null))).toBe("Why?")
    expect(askedBody("Why?", undefined)).toBe("Why?")
  })
})

describe("asksAtFirst", () => {
  const follows = {
    id: "t1",
    agent: { kind: "builtin" as const, id: null },
    agentOff: false,
  }

  it("starts a new comment and a reply in a thread without an agent unticked", () => {
    expect(asksAtFirst(null, false)).toBe(false)
    expect(asksAtFirst({ ...follows, agent: null }, false)).toBe(false)
  })

  it("starts a reply ticked only in a thread that follows an agent offered here", () => {
    expect(asksAtFirst(follows, false)).toBe(true)
    expect(asksAtFirst(follows, true)).toBe(false)
    expect(asksAtFirst({ ...follows, agentOff: true }, false)).toBe(false)
  })
})

describe("asksBlocked", () => {
  it("blocks on an older version", () => {
    const gate = { ...ungated, pinned: true }
    expect(asksBlocked(gate, observerResponder)).toBe(true)
  })

  it("blocks a model agent while no model is connected", () => {
    const gate = { ...ungated, agentAvailable: false }
    expect(asksBlocked(gate, observerResponder)).toBe(true)
    expect(
      asksBlocked(gate, { kind: "mcp", id: "c1", name: "C", ownerId: null })
    ).toBe(false)
  })

  it("lets an open version ask", () => {
    expect(asksBlocked(ungated, observerResponder)).toBe(false)
  })
})
