import { describe, expect, it } from "vitest"

import { fixture } from "@/test/api-fixtures"
import { componentSchemas } from "@/api/schema.zod.gen"

import { markOf, markOfAuthor, observebaseAgentMark, userTint } from "./author"
import {
  isAgentActor,
  madeByBreadcrumb,
  madeByChannel,
  madeByDetail,
  versionActor,
} from "./origin"

function creator(
  actor: {
    origin?: "web" | "cli" | "api" | "mcp" | null
    run_id?: string | null
    client?: string | null
    label?: string
  },
  author: { kind?: "user" | "service_account"; email?: string } = {}
) {
  return fixture(componentSchemas.Creator, {
    actor: {
      kind: "user",
      id: "u1",
      name: "Ada",
      run_id: null,
      client: null,
      origin: null,
      ...actor,
    },
    author: { kind: "user", id: "u1", name: "Ada", ...author },
  })
}

describe("madeByChannel", () => {
  it.each([
    [{ origin: "web" as const }, "Web"],
    [{ origin: "cli" as const }, "CLI"],
    [{ origin: "api" as const }, "API"],
    [{ origin: "mcp" as const }, null],
    [{ origin: "web" as const, run_id: "r1" }, null],
    [{ origin: null }, null],
  ])("names the channel of %j as %j", (actor, channel) => {
    expect(madeByChannel(creator(actor))).toBe(channel)
  })
})

describe("madeByDetail", () => {
  it.each([
    [
      { origin: "cli" as const },
      { email: "ada@example.com" },
      "ada@example.com · CLI",
    ],
    [{ origin: null }, { email: "  " }, ""],
    [
      { origin: "api" as const },
      { kind: "service_account" as const },
      "service account · API",
    ],
  ])("details %j by %j as %j", (actor, author, detail) => {
    expect(madeByDetail(creator(actor, author))).toBe(detail)
  })
})

describe("madeByBreadcrumb", () => {
  it.each([
    [{ origin: "mcp" as const, client: "Cursor" }, "made by Cursor"],
    [{ origin: "mcp" as const }, "made by an MCP client"],
    [{ origin: "web" as const }, null],
  ])("crumbs %j as %j", (actor, crumb) => {
    expect(madeByBreadcrumb(creator(actor))).toBe(crumb)
  })
})

describe("versionActor", () => {
  it("names who saved a version and whether an agent did", () => {
    const meta = {
      actor: creator({ origin: "mcp", label: "Cursor for Ada" }).actor,
    }
    expect(versionActor(meta)).toEqual({
      who: "Cursor for Ada",
      verb: "saved",
      agent: true,
    })
    expect(isAgentActor({ run_id: null, origin: "web" })).toBe(false)
    expect(isAgentActor({ run_id: "r", origin: "web" })).toBe(true)
  })
})

describe("author marks", () => {
  it("tints a user by their id, the same every time", () => {
    expect(userTint("u1")).toBe(userTint("u1"))
    expect([1, 2, 3, 4, 5, 6]).toContain(userTint("someone"))
    expect(userTint("")).toBe(1)
  })

  it.each([
    [
      { kind: "user" as const, id: "u1", name: "Ada Lovelace" },
      { kind: "person", text: "AL" },
    ],
    [
      { kind: "service_account" as const, id: "s1", name: "ci-bot" },
      { kind: "key-agent", text: "CB", tint: null },
    ],
  ])("marks the author %j", (author, mark) => {
    expect(markOfAuthor(author)).toMatchObject(mark)
  })

  it.each([
    [
      { run_id: "r1", origin: "web" as const, client: null },
      observebaseAgentMark,
    ],
    [
      { run_id: null, origin: "mcp" as const, client: "Claude Code" },
      { kind: "person", text: "AD", tint: userTint("u1") },
    ],
    [
      {
        run_id: "r1",
        origin: "mcp" as const,
        client: "Claude Code",
        agent: {
          kind: "mcp" as const,
          name: "Claude Code",
          client: "Claude Code",
        },
      },
      { kind: "claude-agent", text: "CC", tint: userTint("u1") },
    ],
    [
      {
        run_id: "r1",
        origin: "mcp" as const,
        client: null,
        agent: { kind: "mcp" as const, name: "MCP", client: null },
      },
      { kind: "client-agent", text: "MC", tint: userTint("u1") },
    ],
    [
      { run_id: null, origin: "web" as const, client: null },
      { kind: "person", text: "AD" },
    ],
    [
      {
        run_id: "r1",
        origin: "web" as const,
        client: null,
        agent: {
          kind: "custom" as const,
          name: "Checkout watcher",
          client: null,
        },
      },
      { kind: "custom-agent", tint: null },
    ],
    [
      {
        run_id: "r1",
        origin: "api" as const,
        client: null,
        agent: { kind: "a2a" as const, name: "Incident bot", client: null },
      },
      { kind: "a2a-agent", tint: null },
    ],
    [
      {
        run_id: "r1",
        origin: "api" as const,
        client: null,
        agent: {
          kind: "service_account" as const,
          name: "ci-bot",
          client: null,
        },
      },
      { kind: "key-agent", tint: null },
    ],
  ])("marks the actor %j", (actor, mark) => {
    expect(
      markOf({ kind: "user", id: "u1", name: "Ada", ...actor })
    ).toMatchObject(mark)
  })
})
