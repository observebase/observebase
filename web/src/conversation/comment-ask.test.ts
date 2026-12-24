import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"

import {
  asksAtFirst,
  asksBlocked,
  chosenCommentAgent,
  commentAgentToken,
  threadAgentIn,
  type CommentAsk,
} from "./comment-ask"
import { ungated } from "./delivery"
import {
  commentDetailOf,
  observerResponder,
  type AgentListItem,
} from "./responder"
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
    picker: {
      active: true,
      groups: [],
      current: observerResponder,
      choose: () => undefined,
      pick: null,
      resolving: false,
      failed: false,
      retry: () => undefined,
      locked: false,
      reset: () => undefined,
    },
    token,
    agentName: "Observer",
  }
}

describe("commentAgentToken", () => {
  it("names each kind the way a mention does", () => {
    expect(commentAgentToken(agent("o1", "builtin"))).toBe("@observer")
    expect(commentAgentToken(agent("c1", "mcp", { grant_id: "g1" }))).toBe(
      "@[Agent c1](mcp:g1)"
    )
    const account = agent("b1", "service_account", { service_account_id: "k1" })
    expect(commentAgentToken(account)).toBe("@[Agent b1](service_account:k1)")
    const a2a = agent("a1", "a2a")
    expect(commentAgentToken(a2a)).toBe("@[Agent a1](agent:a1)")
    const saved = agent("s1", "custom")
    expect(commentAgentToken(saved)).toBe("@[Agent s1](agent:s1)")
  })

  it("has no token for a connection without its id", () => {
    expect(commentAgentToken(agent("c1", "mcp"))).toBeNull()
  })
})

describe("chosenCommentAgent", () => {
  type Ids = Parameters<typeof chosenCommentAgent>[2]
  const agents = [
    agent("o1", "builtin"),
    agent("c1", "mcp"),
    agent("a1", "a2a"),
  ]
  const none: Ids = { picked: null, seed: null, sticky: undefined }

  function chosen(defaultId: string | null, ids: Ids) {
    return chosenCommentAgent(agents, defaultId, ids)?.id
  }

  it("takes the pick, the thread's agent, the remembered one, the default, then the first", () => {
    expect(chosen("o1", { picked: "a1", seed: "c1", sticky: "o1" })).toBe("a1")
    expect(chosen("o1", { picked: null, seed: "c1", sticky: "o1" })).toBe("c1")
    expect(chosen("a1", { ...none, sticky: "c1" })).toBe("c1")
    expect(chosen("o1", { ...none, sticky: "gone" })).toBe("o1")
    expect(chosen(null, none)).toBe("o1")
    expect(chosenCommentAgent([], null, none)).toBeNull()
  })
})

describe("threadAgentIn", () => {
  type FollowedKind = "builtin" | "mcp" | "service_account" | "a2a"
  const agents = [
    agent("o1", "builtin"),
    agent("c1", "mcp", { grant_id: "g1" }),
    agent("b1", "service_account", { service_account_id: "k1" }),
    agent("a1", "a2a"),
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
    expect(follows("mcp", "other")).toBeUndefined()
  })

  it("follows nothing when the thread has no agent or it is off", () => {
    expect(threadAgentIn(agents, null)).toBeNull()
    const quiet = { id: "t1", agent: null, agentOff: false }
    expect(threadAgentIn(agents, quiet)).toBeNull()
    expect(
      threadAgentIn(agents, {
        id: "t1",
        agent: { kind: "builtin", id: null },
        agentOff: true,
      })
    ).toBeNull()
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

describe("commentDetailOf", () => {
  const detail = commentDetailOf("u1")
  const mine = { kind: "user" as const, id: "u1", name: "Ada" }
  const theirs = { kind: "user" as const, id: "u2", name: "Ben" }

  function listed(overrides: Partial<AgentListItem>) {
    return fixture(componentSchemas.AgentListItem, overrides)
  }

  it("marks the default, the user's own custom agents and proposing agents", () => {
    expect(detail(agent("o1", "builtin"), true)).toBe("Default")
    expect(detail(listed({ kind: "custom", owner: mine }), false)).toBe("Yours")
    expect(detail(listed({ kind: "custom", owner: theirs }), false)).toBe("")
    const proposing = listed({ kind: "a2a", write_mode: "propose" })
    expect(detail(proposing, false)).toBe("Proposes only")
  })

  it("keeps the shared detail for the other kinds", () => {
    const direct = listed({ kind: "a2a", role: "editor", write_mode: "direct" })
    expect(detail(direct, false)).toBe("Editor")
  })
})
