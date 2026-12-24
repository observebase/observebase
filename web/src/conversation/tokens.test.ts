import { describe, expect, it, vi } from "vitest"

import type { ContextChip } from "@/chat/context-chips"

import { timePhrases } from "./time-phrases"
import {
  chipsWithTime,
  contextSummary,
  hashTriggerAt,
  insertThing,
  mentionSpans,
  mergedContext,
  remapTokens,
  segmentsOf,
  spanToRemove,
  timeChip,
  timeToken,
  unreadableText,
  unreadableTokens,
  withoutSpan,
  type Thing,
  type TokenState,
} from "./tokens"

const checkout: Thing = {
  kind: "service",
  id: "tempo/checkout",
  name: "checkout",
  detail: "Service",
  datasource: "tempo",
}
const payments: Thing = {
  kind: "datasource",
  id: "payments-db",
  name: "payments-db",
  detail: "postgres",
}
const overview: Thing = {
  kind: "dashboard",
  id: "d1",
  name: "Checkout overview",
  detail: "Dashboard",
}

function empty(text: string): TokenState {
  return { text, tokens: [], dismissed: [] }
}

function typed(text: string, ...things: Thing[]): TokenState {
  let state = empty("")
  for (const thing of things) {
    const at = `${state.text}#`
    state = insertThing(
      { ...state, text: at },
      at.length - 1,
      at.length,
      thing
    ).state
  }
  return remapTokens(state, `${state.text}${text}`)
}

describe("the # trigger", () => {
  it.each([
    ["#", 1, 0],
    ["why #chec", 9, 4],
    ["why #chec", 6, 4],
    ["why#chec", 8, null],
    ["#chec out", 9, null],
    ["no hash", 7, null],
    ["a #b #c", 7, 5],
    ["see PR #123", 11, null],
    ["see #1a", 7, 4],
  ] as const)("%j at %i opens at %j", (text, caret, want) => {
    expect(hashTriggerAt(text, caret)).toBe(want)
  })
})

describe("inserting a token", () => {
  it("replaces the typed name and adds a space", () => {
    const inserted = insertThing(empty("why is #chec"), 7, 12, checkout)
    expect(inserted.state.text).toBe("why is checkout ")
    expect(inserted.state.tokens).toEqual([
      { start: 7, end: 15, thing: checkout },
    ])
    expect(inserted.caret).toBe(16)
  })

  it("keeps the space that follows and shifts later tokens", () => {
    const before = typed(" and ", payments)
    const at = before.text.length
    const withHash = remapTokens(before, `#p and ${before.text}`)
    expect(withHash.tokens[0]?.start).toBe(7)
    const inserted = insertThing(withHash, 0, 2, checkout)
    expect(inserted.state.text).toBe(`checkout and ${before.text}`)
    expect(inserted.state.tokens.map((token) => token.thing.id)).toEqual([
      "tempo/checkout",
      "payments-db",
    ])
    expect(inserted.state.tokens[1]?.start).toBe(13)
    expect(at).toBe(17)
  })
})

describe("editing around tokens", () => {
  it("shifts tokens after an edit and keeps those before", () => {
    const state = typed(" is slow", checkout)
    expect(state.tokens).toEqual([{ start: 0, end: 8, thing: checkout }])
    const moved = remapTokens(state, `why ${state.text}`)
    expect(moved.tokens[0]).toMatchObject({ start: 4, end: 12 })
    const after = remapTokens(moved, `${moved.text} today`)
    expect(after.tokens[0]).toMatchObject({ start: 4, end: 12 })
  })

  it("finds the edit at the caret when the typed text repeats a token", () => {
    const api: Thing = { kind: "service", id: "t/api", name: "api", detail: "" }
    const one: TokenState = {
      text: "x api",
      tokens: [{ start: 2, end: 5, thing: api }],
      dismissed: [],
    }
    expect(remapTokens(one, "x aapi", 3).tokens).toEqual([
      { start: 3, end: 6, thing: api },
    ])

    const other: Thing = { ...api, id: "j/api" }
    const two: TokenState = {
      text: "api api",
      tokens: [
        { start: 0, end: 3, thing: api },
        { start: 4, end: 7, thing: other },
      ],
      dismissed: [],
    }
    expect(remapTokens(two, "api api api", 4).tokens).toEqual([
      { start: 4, end: 7, thing: api },
      { start: 8, end: 11, thing: other },
    ])
    expect(remapTokens(two, "api", 0).tokens).toEqual([
      { start: 0, end: 3, thing: other },
    ])
  })

  it("turns a token back into text when its name is edited", () => {
    const state = typed(" is slow", checkout)
    expect(remapTokens(state, "checkxout is slow").tokens).toEqual([])
    expect(remapTokens(state, "checkouts is slow").tokens).toHaveLength(1)
    expect(remapTokens(state, "").tokens).toEqual([])
  })

  it("keeps dismissed spans in step with the text", () => {
    const state: TokenState = {
      text: "errors today",
      tokens: [],
      dismissed: [{ start: 7, end: 12 }],
    }
    expect(remapTokens(state, "the errors today").dismissed).toEqual([
      { start: 11, end: 16 },
    ])
  })
})

describe("deleting a token", () => {
  const spans = [{ start: 4, end: 12 }]

  it.each([
    [{ start: 12, end: 12 }, "Backspace", spans[0]],
    [{ start: 8, end: 8 }, "Backspace", spans[0]],
    [{ start: 4, end: 4 }, "Backspace", null],
    [{ start: 4, end: 4 }, "Delete", spans[0]],
    [{ start: 12, end: 12 }, "Delete", null],
    [{ start: 4, end: 12 }, "Backspace", null],
  ] as const)("%j with %s removes %j", (selection, key, want) => {
    expect(spanToRemove(spans, selection, key)).toEqual(want)
  })

  it("removes the whole name and one following space", () => {
    expect(withoutSpan("why checkout is slow", { start: 4, end: 12 })).toEqual({
      text: "why is slow",
      caret: 4,
    })
    expect(withoutSpan("checkout is slow", { start: 0, end: 8 })).toEqual({
      text: "is slow",
      caret: 0,
    })
    expect(withoutSpan("why checkout", { start: 4, end: 12 })).toEqual({
      text: "why ",
      caret: 4,
    })
  })
})

describe("mentions as tokens", () => {
  it("finds picked names and the built-in agent at word edges", () => {
    expect(
      mentionSpans("@Ann Lee and @observer, not @Ann Leeds", ["@Ann Lee"])
    ).toEqual([
      { start: 0, end: 8 },
      { start: 13, end: 22 },
    ])
  })
})

describe("the time token", () => {
  it("is the first phrase outside tokens and not dismissed", () => {
    const text = "today versus the last hour"
    expect(timeToken(text, [], [])?.start).toBe(0)
    expect(timeToken(text, [], [{ start: 0, end: 5 }])?.start).toBe(17)
    expect(timeToken(text, [{ start: 0, end: 5 }], [])?.start).toBe(17)
    expect(timeToken("nothing here", [], [])).toBeNull()
  })

  it("replaces the page's time chip", () => {
    const phrase = timePhrases("the last 6 hours")[0]
    if (phrase === undefined) throw new Error("no phrase")
    const undo = vi.fn()
    const choose = vi.fn()
    const chip = timeChip(phrase, {
      open: false,
      onOpenChange: () => undefined,
      onUndo: undo,
      onChoose: choose,
    })
    expect(chip).toMatchObject({ label: "Last 6 hours", time: true })
    const items = chip.menu?.items ?? []
    expect(items.map((item) => item.label)).toEqual([
      "Last 15 minutes",
      "Last 1 hour",
      "Last 24 hours",
      "Today",
      "Yesterday",
      "Keep as plain text",
    ])
    items[1]?.onSelect()
    expect(choose).toHaveBeenCalledWith("last hour")
    const page: ContextChip[] = [
      { id: "panel", label: "Latency" },
      { id: "window", label: "Last 1 hour", time: true },
      { id: "shown", label: "p99" },
    ]
    expect(chipsWithTime(page, chip).map((c) => c.label)).toEqual([
      "Latency",
      "Last 6 hours",
      "p99",
    ])
    expect(chipsWithTime(page.slice(0, 1), chip).map((c) => c.id)).toEqual([
      "panel",
      "time",
    ])
    expect(chipsWithTime(page, null)).toEqual(page)
    chip.onRemove?.()
    expect(undo).toHaveBeenCalledOnce()
  })
})

describe("drawing tokens", () => {
  it("splits the text around marks and skips overlaps", () => {
    expect(
      segmentsOf("why checkout today", [
        { start: 4, end: 12, kind: "thing" },
        { start: 6, end: 9, kind: "time" },
        { start: 13, end: 18, kind: "time" },
      ])
    ).toEqual([
      { text: "why ", kind: null, at: 0 },
      { text: "checkout", kind: "thing", at: 4 },
      { text: " ", kind: null, at: 12 },
      { text: "today", kind: "time", at: 13 },
    ])
  })
})

describe("readable tokens", () => {
  it("marks only tokens known to be unreadable", () => {
    const state = typed(" and ", checkout, payments)
    const unreadable = unreadableTokens(state.tokens, (thing) =>
      thing.kind === "datasource" ? false : undefined
    )
    expect(unreadable.map((token) => token.thing.name)).toEqual(["payments-db"])
    expect(unreadableText(unreadable)).toBe(
      "You can't read payments-db. Ask for access or remove it."
    )
    expect(unreadableText([])).toBeNull()
  })
})

describe("chips and tokens together", () => {
  it("merges a token a chip already covers", () => {
    const state = typed(" and ", overview, checkout)
    const chips: ContextChip[] = [
      { id: "dashboard", label: "Checkout overview", covers: overview },
      { id: "time", label: "Last 1 hour", time: true },
    ]
    const items = mergedContext(chips, [...state.tokens, ...state.tokens])
    expect(items).toEqual([
      { label: "Checkout overview", kind: "dashboard" },
      { label: "Last 1 hour", kind: "time" },
      { label: "checkout", kind: "service" },
    ])
    expect(contextSummary(items)).toBe(
      "Context: Checkout overview (dashboard), Last 1 hour, checkout (service)."
    )
    expect(contextSummary([])).toBe("")
  })
})
