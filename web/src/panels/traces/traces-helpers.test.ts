import { describe, expect, it, vi } from "vitest"

import { hitTest, locate, reveal, type SpanAnchorLayout } from "./anchors"
import { niceTicks, tickAnchor, tickLimit } from "./ruler"
import {
  ancestorIds,
  collapsedBesideErrors,
  criticalPath,
  errorAncestors,
  filterSpans,
  spanFilters,
} from "./span-filters"
import type { Span } from "./trace-model"

function span(
  id: string,
  parentId: string | null,
  extra: Partial<Span> = {}
): Span {
  return {
    id,
    parentId,
    service: "api",
    operation: "op",
    start: 0,
    duration: 10,
    offset: 0,
    width: 1,
    depth: parentId === null ? 0 : 1,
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

describe("span anchors", () => {
  const layout: SpanAnchorLayout = {
    body: { width: 100, height: 50 },
    spans: [
      {
        rect: { x: 0, y: 0, width: 100, height: 10 },
        span: { id: "a", service: "api", operation: "GET" },
      },
    ],
    resolve: (id) => (id === "hidden" ? "row-9" : undefined),
    reveal: vi.fn(),
  }

  it("finds the span under the pointer", () => {
    expect(hitTest(layout, { x: 50, y: 5 })).toMatchObject({
      kind: "span",
      id: "a",
      quote: "api GET",
    })
    expect(hitTest(layout, { x: 50, y: 40 })).toBeNull()
  })

  it.each<
    [
      string,
      Parameters<typeof locate>[1],
      { x: number; y: number } | null,
      boolean,
    ]
  >([
    [
      "finds a drawn span",
      { kind: "span", id: "a", pos: { x: 0, y: 0 } },
      { x: 0, y: 0 },
      false,
    ],
    [
      "points at the bottom edge for a hidden span",
      { kind: "span", id: "hidden", pos: { x: 0, y: 0 } },
      { x: 0, y: 46 },
      true,
    ],
    [
      "finds nothing for an unknown span",
      { kind: "span", id: "gone", pos: { x: 0, y: 0 } },
      null,
      false,
    ],
    [
      "finds nothing for a span without an id",
      { kind: "span", pos: { x: 0, y: 0 } },
      null,
      false,
    ],
    [
      "finds nothing for another kind",
      { kind: "point", pos: { x: 0, y: 0 } },
      null,
      false,
    ],
  ])("%s", (_, anchor, at, revealed) => {
    const rect = locate(layout, anchor)
    expect(rect === null ? null : { x: rect.x, y: rect.y }).toEqual(
      at === null
        ? null
        : (expect.objectContaining({ x: at.x }) as { x: number; y: number })
    )
    expect(reveal(layout, anchor)).toBe(revealed)
  })
})

describe("ruler ticks", () => {
  it.each<[number, number, number, number[]]>([
    [0, 10, 0, [0]],
    [Infinity, 10, 0, [0]],
    [100, 10, 0, [0, 25, 50, 75, 100]],
    [100, 2, 0, [0, 100]],
    [100, 1, 0, [0]],
    [10, 10, 3, [1, 3, 5, 7, 9]],
  ])(
    "ticks %d ms with at most %d labels from %d",
    (duration, limit, origin, ticks) => {
      expect(niceTicks(duration, limit, origin)).toEqual(ticks)
    }
  )

  it("fits about one label per ninety pixels", () => {
    expect(tickLimit(10)).toBe(2)
    expect(tickLimit(900)).toBeGreaterThan(2)
  })

  it.each<[number, number, number, string]>([
    [0, 100, 500, "start"],
    [100, 100, 500, "end"],
    [50, 100, 0, "middle"],
    [1, 100, 500, "start"],
    [99, 100, 500, "end"],
    [50, 100, 500, "middle"],
  ])("anchors a tick at %d of %d ms on %d px", (tick, duration, px, anchor) => {
    expect(tickAnchor(tick, duration, px)).toBe(anchor)
  })
})

describe("span filters", () => {
  const spans = [
    span("root", null, { start: 0, duration: 100, hasChildren: true }),
    span("a", "root", { start: 0, duration: 50, service: "db", error: true }),
    span("b", "root", { start: 40, duration: 60, statusMessage: "Timeout" }),
    span("c", "root", { start: 40, duration: 60 }),
  ]

  it("reads filters from the display", () => {
    expect(
      spanFilters({
        spanSearch: " time ",
        serviceNames: ["db", 3],
        excludeServices: true,
        spanNames: ["op"],
        minSpanDuration: 5,
        maxSpanDuration: Infinity,
        matchesOnly: true,
        criticalPathOnly: true,
      })
    ).toEqual({
      search: "time",
      serviceNames: ["db"],
      excludeServices: true,
      spanNames: ["op"],
      excludeSpanNames: false,
      minDuration: 5,
      maxDuration: null,
      matchesOnly: true,
      criticalPathOnly: true,
    })
  })

  it("follows the spans that finish last, preferring the earlier start", () => {
    expect([...criticalPath(spans)]).toEqual(["root", "b"])
  })

  it("lists ancestors once even through a cycle", () => {
    const loop = [span("x", "y"), span("y", "x")]
    expect(ancestorIds(loop, "x")).toEqual(["y", "x"])
    expect(ancestorIds(spans, "a")).toEqual(["root"])
  })

  it("marks the ancestors of errors once", () => {
    const errors = [...spans, span("d", "root", { error: true })]
    expect([...errorAncestors(errors)]).toEqual(["a", "root", "d"])
  })

  it("collapses the branches that hold no error", () => {
    const tree = [
      span("root", null, { hasChildren: true }),
      span("ok", "root", { hasChildren: true }),
      span("ok-child", "ok"),
      span("bad", "root", { hasChildren: true }),
      span("bad-child", "bad", { error: true }),
    ]
    expect([...collapsedBesideErrors(tree)]).toEqual(["ok"])
    expect(
      collapsedBesideErrors(tree.map((item) => ({ ...item, error: false })))
        .size
    ).toBe(0)
  })

  it("keeps only matches on the critical path and marks children again", () => {
    const filters = spanFilters({
      spanSearch: "timeout",
      matchesOnly: true,
      criticalPathOnly: true,
    })
    const result = filterSpans(spans, filters)
    expect(result.spans.map((s) => [s.id, s.hasChildren])).toEqual([
      ["b", false],
    ])
    expect(result.notes).toEqual([
      "1 of 4 spans match the filters.",
      "Showing the 2 spans on the critical path.",
    ])
  })

  it("keeps every span when nothing filters", () => {
    const result = filterSpans(spans, spanFilters({}))
    expect(result.spans).toBe(spans)
    expect(result.matched).toBeNull()
  })

  it.each<[Record<string, unknown>, string[]]>([
    [{ serviceNames: ["db"], excludeServices: true }, ["root", "b", "c"]],
    [{ spanNames: ["op"] }, ["root", "a", "b", "c"]],
    [{ spanNames: ["op"], excludeSpanNames: true }, []],
    [{ minSpanDuration: 60 }, ["root", "b", "c"]],
    [{ maxSpanDuration: 50 }, ["a"]],
  ])("matches spans by %j", (display, matched) => {
    expect([
      ...(filterSpans(spans, spanFilters(display)).matched ?? []),
    ]).toEqual(matched)
  })
})
