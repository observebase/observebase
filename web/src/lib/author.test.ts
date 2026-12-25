import { describe, expect, it } from "vitest"

import {
  actingLine,
  actorText,
  isObserverActor,
  markOf,
  userTint,
  markOfParticipant,
  markOfParty,
} from "./author"

const priya = { kind: "user" as const, id: "u1", name: "Priya" }

describe("actingLine", () => {
  it.each([
    [
      { kind: "builtin" as const, name: "Observer", client: null },
      "Asked by Priya",
    ],
    [
      { kind: "service_account" as const, name: "Pager", client: null },
      "Service account",
    ],
    [
      { kind: "custom" as const, name: "Checkout watcher", client: null },
      "Priya's custom agent",
    ],
    [{ kind: "a2a" as const, name: "Pager", client: null }, "A2A agent"],
    [
      {
        kind: "custom" as const,
        name: "Checkout watcher",
        client: null,
        deleted: true,
      },
      "Priya's deleted custom agent",
    ],
    [
      { kind: "a2a" as const, name: "Pager", client: null, deleted: true },
      "Deleted A2A agent",
    ],
  ])("says who %j acted for", (agent, line) => {
    expect(actingLine({ acting_for: priya, agent, run_id: "r1" })).toBe(line)
  })

  it.each([
    [{ kind: "mcp" as const, name: "Cursor", client: "Cursor" }, "Via Cursor"],
    [{ kind: "mcp" as const, name: "MCP", client: null }, "Via MCP"],
  ])("says a user went through the client %j", (agent, line) => {
    expect(actingLine({ acting_for: priya, agent, run_id: null })).toBe(line)
  })

  it("calls a connected agent in a run the user's agent", () => {
    const agent = { kind: "mcp" as const, name: "Claude Code", client: null }
    expect(actingLine({ acting_for: priya, agent, run_id: "r1" })).toBe(
      "Priya's agent"
    )
    expect(actingLine({ acting_for: null, agent, run_id: "r1" })).toBe(
      "Connected agent"
    )
  })

  it("says nothing when a user acted themselves", () => {
    expect(
      actingLine({ acting_for: null, agent: null, run_id: null })
    ).toBeNull()
  })

  it("keeps who an agent acted for in text that has no tooltip", () => {
    expect(
      actorText({
        label: "Observer",
        acting_for: priya,
        agent: { kind: "builtin", name: "Observer", client: null },
        run_id: "r1",
      })
    ).toBe("Observer, asked by Priya")
    expect(
      actorText({
        label: "Priya",
        acting_for: priya,
        agent: { kind: "mcp", name: "Cursor", client: "Cursor" },
        run_id: null,
      })
    ).toBe("Priya, via Cursor")
    expect(
      actorText({
        label: "Pager",
        acting_for: priya,
        agent: { kind: "a2a", name: "Pager", client: null },
        run_id: "r2",
      })
    ).toBe("Pager, A2A agent")
    expect(
      actorText({
        label: "Priya",
        acting_for: null,
        agent: null,
        run_id: null,
      })
    ).toBe("Priya")
  })
})

describe("markOf", () => {
  const who = { kind: "user" as const, id: "u1", name: "Priya" }

  it.each([
    [
      { kind: "builtin" as const, name: "Observer", client: null },
      "observebase-agent",
    ],
    [
      { kind: "custom" as const, name: "Checkout watcher", client: null },
      "custom-agent",
    ],
    [{ kind: "a2a" as const, name: "Incident bot", client: null }, "a2a-agent"],
    [
      { kind: "service_account" as const, name: "pager", client: null },
      "key-agent",
    ],
    [
      { kind: "mcp" as const, name: "Cursor", client: "Cursor" },
      "client-agent",
    ],
    [
      { kind: "mcp" as const, name: "Claude Code", client: "Claude Code" },
      "claude-agent",
    ],
  ])("draws the mark of %j on an actor with a run", (agent, kind) => {
    expect(
      markOf({
        ...who,
        origin: agent.kind === "mcp" ? "mcp" : "web",
        client: agent.client,
        run_id: "r1",
        agent,
      })
    ).toMatchObject({ kind })
  })

  it("draws the mark of an alert rule that opened an alert", () => {
    expect(
      markOf({
        kind: "alert_rule",
        id: "r1",
        name: "Checkout errors",
        origin: null,
        client: null,
        run_id: null,
        agent: null,
      })
    ).toMatchObject({ kind: "alert-rule", tint: null })
  })

  it("draws the user's own mark for a user acting through an MCP client", () => {
    expect(
      markOf({
        ...who,
        origin: "mcp",
        client: "Cursor",
        run_id: null,
        agent: { kind: "mcp", name: "Cursor", client: "Cursor" },
      })
    ).toMatchObject({ kind: "person", text: "PR", tint: userTint(who.id) })
  })

  it("keeps the user's mark when no agent is sent for an MCP action", () => {
    expect(
      markOf({
        ...who,
        origin: "mcp",
        client: "Cursor",
        run_id: null,
        agent: null,
      })
    ).toMatchObject({ kind: "person", text: "PR" })
  })

  it("falls back to the run and the origin when no agent is sent", () => {
    const base = { ...who, origin: null, client: null, agent: null }
    expect(markOf({ ...base, run_id: "r1" })).toMatchObject({
      kind: "observebase-agent",
    })
    expect(markOf({ ...base, run_id: null })).toMatchObject({
      kind: "person",
      text: "PR",
    })
  })
})

describe("isObserverActor", () => {
  it.each([
    [{ kind: "builtin" as const, name: "Observer", client: null }, true],
    [
      { kind: "custom" as const, name: "Checkout watcher", client: null },
      false,
    ],
    [{ kind: "a2a" as const, name: "Incident bot", client: null }, false],
    [{ kind: "service_account" as const, name: "pager", client: null }, false],
    [{ kind: "mcp" as const, name: "Cursor", client: "Cursor" }, false],
  ])("reads a run of the %j agent as the Observer: %s", (agent, observer) => {
    expect(isObserverActor({ run_id: "r1", agent })).toBe(observer)
  })

  it("falls back to the run when no agent is sent", () => {
    expect(isObserverActor({ run_id: "r1" })).toBe(true)
    expect(isObserverActor({ run_id: null })).toBe(false)
  })
})

describe("markOfParty", () => {
  it("marks Observer, a named agent, a key and a user", () => {
    expect(
      markOfParty({ kind: "agent", id: "a1", name: "Observer" }).kind
    ).toBe("observebase-agent")
    expect(
      markOfParty({ kind: "agent", id: "a2", name: "Checkout watcher" }).kind
    ).toBe("custom-agent")
    expect(
      markOfParty({ kind: "service_account", id: "k1", name: "Pager" }).kind
    ).toBe("key-agent")
    const user = markOfParty({ kind: "user", id: "u1", name: "Priya Rao" })
    expect(user).toMatchObject({ kind: "person", text: "PR" })
  })
})

describe("markOfParticipant", () => {
  const base = { id: "p1", name: "Priya Rao", agent_kind: null, client: null }

  it("marks each kind of agent by its agent_kind", () => {
    expect(
      markOfParticipant({ ...base, kind: "agent", agent_kind: "builtin" }).kind
    ).toBe("observebase-agent")
    expect(
      markOfParticipant({ ...base, kind: "agent", agent_kind: "custom" }).kind
    ).toBe("custom-agent")
    expect(
      markOfParticipant({ ...base, kind: "agent", agent_kind: "a2a" }).kind
    ).toBe("a2a-agent")
    expect(
      markOfParticipant({
        ...base,
        kind: "agent",
        agent_kind: "service_account",
      }).kind
    ).toBe("key-agent")
    expect(
      markOfParticipant({
        ...base,
        kind: "agent",
        agent_kind: "mcp",
        client: "Claude Code",
      }).kind
    ).toBe("claude-agent")
  })

  it("derives a user's tint from the id and falls back for a gone agent", () => {
    expect(markOfParticipant({ ...base, kind: "user" })).toEqual({
      kind: "person",
      text: "PR",
      tint: userTint("p1"),
    })
    expect(markOfParticipant({ ...base, id: null, kind: "agent" }).kind).toBe(
      "custom-agent"
    )
    expect(markOfParticipant({ ...base, kind: "service_account" }).kind).toBe(
      "key-agent"
    )
  })
})
