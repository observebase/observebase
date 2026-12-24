import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"

import {
  matchesActivityFilter,
  touchesObservation,
  type ActivityEvent,
} from "./activity-match"

function activity(patch: Partial<ActivityEvent> = {}): ActivityEvent {
  return {
    ...fixture(componentSchemas.ActivityEvent, {
      seq: 1,
      type: "dashboard.created",
      target: { kind: "dashboard", id: "d1" },
      folder_id: "f1",
      actor: { kind: "user", id: "u1", name: "Ada", label: "Ada" },
    }),
    ...patch,
  }
}

describe("matchesActivityFilter", () => {
  it.each([
    [{}, true],
    [{ folderId: "f1" }, true],
    [{ folderId: "f2" }, false],
    [{ folderId: null }, true],
    [{ types: [] }, true],
    [{ types: ["dashboard.created"] }, true],
    [{ types: ["run.failed"] }, false],
    [{ folderId: "f1", types: ["run.failed"] }, false],
  ])("matches %j: %s", (filter, expected) => {
    expect(matchesActivityFilter(activity(), filter)).toBe(expected)
  })
})

describe("touchesObservation", () => {
  const observation = {
    id: "o1",
    thread_id: "t1",
    blocks: [{ run_id: "r1" }, { run_id: null }],
  }
  const user = activity().actor
  const agent = { ...user, run_id: "r9" }

  it.each([
    [
      "the observation itself",
      { kind: "observation", id: "o1" },
      {},
      user,
      "observation",
    ],
    ["another observation", { kind: "observation", id: "o2" }, {}, user, null],
    [
      "a run behind one of its blocks",
      { kind: "run", id: "r1" },
      {},
      user,
      "observation",
    ],
    ["an unrelated run", { kind: "run", id: "r2" }, {}, user, null],
    [
      "its thread by a user",
      { kind: "thread", id: "t1" },
      {},
      user,
      "discussion",
    ],
    [
      "its thread by an agent run",
      { kind: "thread", id: "t1" },
      {},
      agent,
      "both",
    ],
    [
      "another thread that names it",
      { kind: "thread", id: "t2" },
      { object: { kind: "observation", id: "o1" } },
      user,
      "discussion",
    ],
    [
      "another thread about something else",
      { kind: "thread", id: "t2" },
      { object: { kind: "dashboard", id: "o1" } },
      user,
      null,
    ],
    ["a dashboard", { kind: "dashboard", id: "o1" }, {}, user, null],
  ] as const)("reports %s as %s", (_name, target, data, actor, expected) => {
    const event = activity({ target, data, actor })
    expect(touchesObservation(event, observation)).toBe(expected)
  })

  it.each([
    { kind: "builtin" as const, name: "Observer", client: null },
    { kind: "custom" as const, name: "Checkout watcher", client: null },
    { kind: "a2a" as const, name: "Incident bot", client: null },
    { kind: "service_account" as const, name: "pager", client: null },
    { kind: "mcp" as const, name: "Cursor", client: "Cursor" },
  ])("reports its thread's reply by a run of the %j agent as both", (kind) => {
    const event = activity({
      target: { kind: "thread", id: "t1" },
      actor: { ...user, run_id: "r9", agent: kind },
    })
    expect(touchesObservation(event, observation)).toBe("both")
  })

  it("treats an observation with no blocks loaded as having no runs", () => {
    const event = activity({ target: { kind: "run", id: "r1" } })
    expect(touchesObservation(event, { id: "o1", thread_id: "t1" })).toBeNull()
  })
})
