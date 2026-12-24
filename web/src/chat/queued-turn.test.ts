import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture, type Partially } from "@/test/api-fixtures"

import { joinQueued, type QueuedTurn } from "./queued-turn"

function waiting(patch: Partially<QueuedTurn> = {}) {
  return fixture(componentSchemas.QueuedTurn, {
    prompt: "Then check payments",
    kind: "ask",
    state: "waiting",
    context: [],
    ...patch,
  })
}

describe("joinQueued", () => {
  it("adds the next message below the one that waits", () => {
    expect(
      joinQueued(waiting(), { prompt: "And the cart", kind: "ask" })
    ).toEqual({ prompt: "Then check payments\n\nAnd the cart", kind: "ask" })
  })

  it("sends the message alone when nothing waits or it already starts", () => {
    const next = { prompt: "And the cart", kind: "ask" as const }
    expect(joinQueued(null, next)).toBe(next)
    expect(joinQueued(waiting({ state: "starting" }), next)).toBe(next)
  })

  it("keeps the kind of work that waits over a plain question", () => {
    const next = { prompt: "And the cart", kind: "ask" as const }
    expect(joinQueued(waiting({ kind: "revise" }), next).kind).toBe("revise")
    expect(
      joinQueued(waiting(), { ...next, kind: "investigate" as const }).kind
    ).toBe("investigate")
  })

  it("keeps each reference once and the newest time range", () => {
    const service = { kind: "service" as const, id: "payments" }
    const range = (from: string) => ({
      kind: "time_range" as const,
      from,
      to: "2026-12-16T10:00:00Z",
    })
    const joined = joinQueued(
      waiting({
        context: [
          {
            ...service,
            parent_id: null,
            name: "payments",
            from: null,
            to: null,
          },
          {
            ...range("2026-12-16T08:00:00Z"),
            id: null,
            parent_id: null,
            name: "",
          },
        ],
      }),
      {
        prompt: "And the cart",
        kind: "ask",
        context: [service, range("2026-12-16T09:00:00Z")],
      }
    )
    expect(joined.context).toEqual([service, range("2026-12-16T09:00:00Z")])
  })
})
