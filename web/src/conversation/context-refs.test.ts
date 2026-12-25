import { describe, expect, it } from "vitest"

import type { ContextChip } from "@/chat/context-chips"

import {
  contextLabel,
  contextRefs,
  leftOutText,
  maxContextRefs,
  queryText,
  refInputsOf,
  withContext,
} from "./context-refs"
import type { Subject } from "./send-plan"
import type { Thing, ThingToken } from "./tokens"

const dashboard: Subject = { kind: "dashboard", id: "d1" }

function token(thing: Thing): ThingToken {
  return { start: 0, end: 1, thing }
}

const cart: Thing = {
  kind: "service",
  id: "tempo/cart",
  name: "cart",
  detail: "Service in Tempo",
  datasource: "tempo",
}

function chip(covers: ContextChip["covers"]): ContextChip {
  return {
    id: "chip",
    label: "chip",
    ...(covers === undefined ? {} : { covers }),
  }
}

describe("the references a message carries", () => {
  it("sends a chip and a token as typed references with ids", () => {
    expect(
      contextRefs({
        chips: [
          chip({ kind: "dashboard", id: "d1" }),
          chip({ kind: "panel", id: "p1" }),
        ],
        tokens: [token(cart)],
        subject: dashboard,
        window: null,
      })
    ).toEqual([
      { kind: "dashboard", id: "d1" },
      { kind: "panel", id: "p1", parent_id: "d1" },
      { kind: "service", id: "cart", parent_id: "tempo" },
    ])
  })

  it("sends a token once when a chip already covers it", () => {
    const refs = contextRefs({
      chips: [chip({ kind: "dashboard", id: "d1" })],
      tokens: [
        token({
          kind: "dashboard",
          id: "d1",
          name: "Checkout",
          detail: "Dashboard",
        }),
        token({
          kind: "datasource",
          id: "prom",
          name: "Prometheus",
          detail: "prometheus",
        }),
      ],
      subject: dashboard,
      window: null,
    })
    expect(refs).toEqual([
      { kind: "dashboard", id: "d1" },
      { kind: "datasource", id: "prom" },
    ])
  })

  it("adds the window the time chip names as a time range", () => {
    expect(
      contextRefs({
        chips: [],
        tokens: [],
        subject: null,
        window: { from: "now-6h", to: "now" },
      })
    ).toEqual([{ kind: "time_range", from: "now-6h", to: "now" }])
  })

  it("leaves out a panel that has no dashboard to belong to, and chips that cover nothing", () => {
    expect(
      contextRefs({
        chips: [chip({ kind: "panel", id: "p1" }), chip(undefined)],
        tokens: [
          token({ kind: "panel", id: "p2", name: "Latency", detail: "Panel" }),
        ],
        subject: null,
        window: null,
      })
    ).toEqual([])
  })

  it("keeps a service named without its datasource as its name", () => {
    expect(
      contextRefs({
        chips: [],
        tokens: [
          token({ kind: "service", id: "cart", name: "cart", detail: "" }),
        ],
        subject: null,
        window: null,
      })
    ).toEqual([{ kind: "service", id: "cart" }])
  })

  it("sends an @ mention of a user or an agent as a reference, once", () => {
    const ann = "0b9d6a54-3c1f-4e0e-8c53-5a3f1c2d7e11"
    const grant = "7a1c5e22-0f3d-4b7e-9a4e-6c1d2b3a4f55"
    const body = `@[Ann](user:${ann}) and @observer and @[Claude](mcp:${grant}) and @[Ann](user:${ann}) again`
    expect(
      contextRefs({
        chips: [],
        tokens: [],
        subject: dashboard,
        window: null,
        mentions: body,
      })
    ).toEqual([
      { kind: "user", id: ann },
      { kind: "agent", id: "observer" },
      { kind: "agent", id: grant },
    ])
    expect(
      contextRefs({ chips: [], tokens: [], subject: dashboard, window: null })
    ).toEqual([])
  })

  it("adds the field only when there is something to send", () => {
    expect(withContext(undefined)).toEqual({})
    expect(withContext([])).toEqual({})
    expect(withContext([{ kind: "datasource", id: "prom" }])).toEqual({
      context: [{ kind: "datasource", id: "prom" }],
    })
  })

  it("turns recorded references back into ones to send, without an alert, which only a wake adds", () => {
    expect(
      refInputsOf([
        {
          kind: "panel",
          id: "p1",
          parent_id: "d1",
          name: "Latency",
          from: null,
          to: null,
        },
        {
          kind: "time_range",
          id: null,
          parent_id: null,
          name: "",
          from: "now-1h",
          to: "now",
        },
        {
          kind: "alert",
          id: "a1",
          parent_id: null,
          name: "DiskFull",
          from: null,
          to: null,
        },
      ])
    ).toEqual([
      { kind: "panel", id: "p1", parent_id: "d1" },
      { kind: "time_range", from: "now-1h", to: "now" },
    ])
  })

  it("sends the reference a chip holds as it is", () => {
    const ref = {
      kind: "query" as const,
      parent_id: "loki",
      query: "{a}",
      from: "now-1h",
      to: "now",
    }
    expect(
      contextRefs({
        chips: [{ id: "results", label: "These results", ref }],
        tokens: [],
        subject: null,
        window: null,
      })
    ).toEqual([ref])
  })

  it("turns a recorded query back into one to send and labels it by its text", () => {
    const recorded = {
      kind: "query" as const,
      id: null,
      parent_id: "loki",
      name: "loki",
      from: "now-1h",
      to: "now",
      language: "logql" as const,
      query: '{app="cart"}\n|= "x"',
    }
    expect(refInputsOf([recorded])[0]).toEqual({
      kind: "query",
      parent_id: "loki",
      from: "now-1h",
      to: "now",
      language: "logql",
      query: recorded.query,
    })
    expect(contextLabel(recorded)).toEqual({
      label: '{app="cart"} |= "x"',
      title: 'Query: {app="cart"} |= "x"',
    })
  })

  it("shortens a long query to one line", () => {
    expect(queryText("a".repeat(80))).toBe(`${"a".repeat(60)}...`)
    expect(queryText("  up\n  and down ")).toBe("up and down")
  })

  it("labels a recorded reference by what the server read, falling back to its id", () => {
    expect(
      contextLabel({
        kind: "dashboard",
        id: "d1",
        parent_id: null,
        name: "Checkout",
        from: null,
        to: null,
      })
    ).toEqual({ label: "Checkout", title: "Dashboard: Checkout" })
    expect(
      contextLabel({
        kind: "datasource",
        id: "prom",
        parent_id: null,
        name: "",
        from: null,
        to: null,
      }).label
    ).toBe("prom")
    expect(
      contextLabel({
        kind: "time_range",
        id: null,
        parent_id: null,
        name: "",
        from: "now-6h",
        to: "now",
      })
    ).toEqual({ label: "now-6h to now", title: "Time range: now-6h to now" })
    expect(
      contextLabel({
        kind: "user",
        id: "u1",
        parent_id: null,
        name: "Ann",
        from: null,
        to: null,
      })
    ).toEqual({ label: "Ann", title: "User: Ann" })
  })
})

describe("the cap on references", () => {
  const chips = Array.from({ length: 15 }, (_, i) =>
    chip({ kind: "saved_search", id: `s${i}` })
  )
  const tokens = Array.from({ length: 8 }, (_, i) =>
    token({ kind: "datasource", id: `d${i}`, name: `d${i}`, detail: "" })
  )

  it("keeps the named things before the page's chips when there are too many", () => {
    const refs = contextRefs({
      chips,
      tokens,
      subject: null,
      window: { from: "now-1h", to: "now" },
    })
    expect(refs).toHaveLength(maxContextRefs)
    expect(refs.filter((ref) => ref.kind === "datasource")).toHaveLength(8)
    expect(refs.some((ref) => ref.kind === "time_range")).toBe(true)
    expect(refs.filter((ref) => ref.kind === "saved_search")).toHaveLength(11)
    expect(refs.slice(0, 11).every((ref) => ref.kind === "saved_search")).toBe(
      true
    )
  })

  it("sends everything under the cap in order", () => {
    expect(
      contextRefs({
        chips: chips.slice(0, 2),
        tokens,
        subject: null,
        window: null,
      })
    ).toHaveLength(10)
  })
})

describe("the note about left out references", () => {
  it("says nothing for none and counts the rest", () => {
    expect(leftOutText(0)).toBeNull()
    expect(leftOutText(1)).toBe(
      "1 reference left out: you can't read it or it no longer exists"
    )
    expect(leftOutText(3)).toBe(
      "3 references left out: you can't read them or they no longer exist"
    )
  })
})
