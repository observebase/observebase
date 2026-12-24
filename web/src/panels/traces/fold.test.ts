import { describe, expect, it } from "vitest"

import {
  foldedRows,
  foldGroups,
  foldLabel,
  moreLabel,
  revealSpan,
  rowId,
  type Row,
} from "./fold"
import type { Span } from "./trace-model"

function span(
  id: string,
  parentId: string | null,
  depth: number,
  extra: Partial<Span> = {}
): Span {
  return {
    id,
    parentId,
    service: "api",
    operation: "op",
    start: 0,
    duration: 1,
    offset: 0,
    width: 0.1,
    depth,
    slot: 0,
    error: false,
    statusMessage: "",
    hasChildren: false,
    attributes: [],
    kind: null,
    events: [],
    links: [],
    ...extra,
  }
}

const root = span("root", null, 0, { hasChildren: true })
const calls = Array.from({ length: 4 }, (_, i) =>
  span(`c${i}`, "root", 1, { duration: i + 1, error: i === 0, offset: i / 10 })
)
const grandchild = span("g", "c3", 2)
const other = span("o", "root", 1, { operation: "other" })
const spans = [
  root,
  calls[0],
  calls[1],
  calls[2],
  calls[3],
  grandchild,
  other,
].filter((s): s is Span => s !== undefined)

function ids(rows: Row[]) {
  return rows.map(rowId)
}

describe("folding repeated calls", () => {
  const groups = foldGroups(spans, 3)
  const group = [...groups.values()][0]

  it("folds siblings with the same service and operation above the threshold", () => {
    expect(groups.size).toBe(1)
    expect(group).toMatchObject({
      parentId: "root",
      count: 4,
      totalMs: 10,
      slowestMs: 4,
      errors: 1,
      offset: 0,
    })
    expect(group?.slowest.map((s) => s.id)).toEqual(["c3", "c2", "c1", "c0"])
  })

  it("shows every span when nothing folds", () => {
    expect(
      ids(foldedRows(spans, new Map(), new Set(["c3"]), new Map()))
    ).toEqual(["root", "c0", "c1", "c2", "c3", "o"])
  })

  it("shows one fold row in place of the folded calls", () => {
    expect(ids(foldedRows(spans, groups, new Set(), new Map()))).toEqual([
      "root",
      "fold:root:api:op",
      "o",
    ])
  })

  it("opens the slowest calls of a fold with their children and offers more", () => {
    expect(
      ids(
        foldedRows(spans, groups, new Set(), new Map([["fold:root:api:op", 2]]))
      )
    ).toEqual([
      "root",
      "fold:root:api:op",
      "c3",
      "g",
      "c2",
      "fold:root:api:op:more",
      "o",
    ])
  })

  it("keeps a collapsed opened call's children hidden and skips spans under a collapsed span", () => {
    expect(
      ids(
        foldedRows(
          spans,
          groups,
          new Set(["c3"]),
          new Map([["fold:root:api:op", 9]])
        )
      )
    ).toEqual(["root", "fold:root:api:op", "c3", "c2", "c1", "c0", "o"])
    expect(
      ids(foldedRows(spans, groups, new Set(["root"]), new Map()))
    ).toEqual(["root"])
  })

  it.each<[number, string]>([
    [0, "10 ms total, slowest 4 ms"],
    [1, "10 ms total, slowest 4 ms, 1 error"],
    [2, "10 ms total, slowest 4 ms, 2 errors"],
  ])("labels a fold with %d errors", (errors, label) => {
    const folded = { ...(group ?? must()), errors }
    expect(foldLabel(folded, (ms) => `${ms} ms`)).toBe(label)
  })

  it("offers at most a page more", () => {
    const big = { ...(group ?? must()), count: 120 }
    expect(moreLabel(big, 10)).toBe("Show 50 more of 110")
    expect(moreLabel(big, 100)).toBe("Show 20 more of 20")
  })

  it("opens the folds above a span far enough to show it", () => {
    const opened = revealSpan(new Map(), groups, spans, "g")
    expect([...opened]).toEqual([["fold:root:api:op", 50]])
    expect(revealSpan(opened, groups, spans, "g")).toBe(opened)
    const none = new Map<string, number>()
    expect(revealSpan(none, new Map(), spans, "g")).toBe(none)
    expect(revealSpan(none, groups, spans, "missing")).toBe(none)
  })
})

function must(): never {
  throw new Error("expected a fold group")
}
