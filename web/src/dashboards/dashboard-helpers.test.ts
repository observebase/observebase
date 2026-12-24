import { describe, expect, it, vi } from "vitest"

import type { Dashboard, DataPanel } from "@/spec"

import { appendPanel, freePanelId, gridBottom } from "./append-panel"
import { bulkMoveResult, splitByFolder } from "./bulk-move"
import { pickDashboard, targetFor, validateByTitleSearch } from "./by-title"
import { columnsFor, fitLayout, gridColumns, pixelWidth } from "./fit-layout"
import { listSummary } from "./folder-groups"
import { stackedColumns } from "./stack-heights"
import { createLimiter } from "./limiter"
import { requestTags, taggedLinks } from "./tag-links"

const stat = (id: string, y: number, h = 4): DataPanel => ({
  id,
  type: "stat",
  title: id,
  gridPos: { x: 0, y, w: 12, h },
  queries: [{ query: "q" }],
})

const spec: Dashboard = {
  specVersion: "0",
  title: "Shop",
  time: { from: "now-1h", to: "now" },
  panels: [stat("a", 0), stat("a-2", 4)],
}

describe("appending a panel", () => {
  it("picks a free id and puts the panel under the grid", () => {
    expect(freePanelId(spec, "b")).toBe("b")
    expect(freePanelId(spec, "a")).toBe("a-3")
    expect(gridBottom(spec)).toBe(8)
    const next = appendPanel(spec, "a", ({ id, y }) => stat(id, y))
    expect(next.panels.at(-1)).toMatchObject({ id: "a-3", gridPos: { y: 8 } })
  })

  it.each([
    [[stat("c", 2)], 6],
    [[], 11],
  ])("adds into a collapsed last row with children %j", (children, y) => {
    const withRow: Dashboard = {
      ...spec,
      panels: [
        ...spec.panels,
        {
          id: "r",
          type: "row",
          title: "R",
          collapsed: true,
          gridPos: { x: 0, y: 10, w: 24, h: 1 },
          panels: children,
        },
      ],
    }
    const next = appendPanel(withRow, "n", ({ id, y: at }) => stat(id, at))
    expect(next.panels.at(-1)).toMatchObject({
      panels: [...children, { id: "n", gridPos: { y } }],
    })
    expect(gridBottom(withRow)).toBe(11)
  })
})

describe("moving dashboards in bulk", () => {
  it("splits the selection by its folder", () => {
    const a = { folder: { id: "f1" } }
    const b = { folder: { id: "f2" } }
    expect(splitByFolder([a, b], "f1")).toEqual({ moving: [b], staying: [a] })
  })

  it.each([
    [
      { moved: 2, already: 0, failed: [] },
      "success",
      "Moved 2 dashboards to Ops",
    ],
    [
      { moved: 1, already: 1, failed: [] },
      "success",
      "Moved 1 dashboard to Ops. 1 was already there.",
    ],
    [
      { moved: 1, already: 2, failed: [] },
      "success",
      "Moved 1 dashboard to Ops. 2 were already there.",
    ],
    [{ moved: 0, already: 1, failed: [] }, "info", "It is already in Ops."],
    [{ moved: 0, already: 2, failed: [] }, "info", "Both are already in Ops."],
    [{ moved: 0, already: 3, failed: [] }, "info", "All 3 are already in Ops."],
    [
      { moved: 0, already: 0, failed: [{ title: "A", reason: "denied." }] },
      "error",
      "Could not move A (denied).",
    ],
    [
      {
        moved: 1,
        already: 0,
        failed: ["A", "B", "C"].map((title) => ({ title, reason: "gone" })),
      },
      "error",
      "Moved 1 of 4 dashboards to Ops. Could not move A (gone), B (gone) or C (gone).",
    ],
  ])("reports %j", (counts, kind, text) => {
    expect(bulkMoveResult({ folder: "Ops", ...counts })).toEqual({ kind, text })
  })
})

describe("opening a dashboard by title", () => {
  const candidates = [
    { id: "1", title: "Shop" },
    { id: "2", title: "shop" },
    { id: "3", title: "Cart" },
    { id: "4", title: "Cart" },
  ]

  it.each([
    ["Shop", "1"],
    ["SHOP", undefined],
    ["cart", undefined],
    ["Cart", undefined],
    ["Other", undefined],
  ])("picks %s", (title, id) => {
    expect(pickDashboard(title, candidates)).toBe(id)
  })

  it("lists the matches when no single dashboard has the title", () => {
    expect(targetFor(undefined, candidates)).toEqual({ kind: "none" })
    expect(targetFor("Shop", candidates)).toEqual({
      kind: "dashboard",
      id: "1",
    })
    expect(targetFor("Cart", candidates)).toEqual({
      kind: "list",
      title: "Cart",
    })
  })

  it.each([
    [
      {
        title: ["  Shop ", "x"],
        from: "now-1h",
        "var-env": "prod",
        panel: "s1",
      },
      { title: "Shop", from: "now-1h", "var-env": ["prod"] },
    ],
    [{ title: " " }, {}],
    [{ title: "a\0b" }, {}],
    [{ title: 4 }, {}],
  ])("carries only the range and variables from %j", (raw, search) => {
    expect(validateByTitleSearch(raw)).toEqual(search)
  })
})

describe("fitting the layout to the screen", () => {
  it("computes widths in columns", () => {
    expect(pixelWidth(1200, 24)).toBe(1200)
    expect(columnsFor(undefined, 1200)).toBe(1)
    expect(columnsFor(500, 1200)).toBe(11)
    expect(columnsFor(5000, 1200)).toBe(24)
  })

  it("widens panels that are narrower than their renderer needs", () => {
    const layout = [
      { i: "a", x: 0, y: 0, w: 6, h: 2 },
      { i: "b", x: 6, y: 0, w: 6, h: 2 },
      { i: "c", x: 12, y: 0, w: 6, h: 2 },
      { i: "d", x: 0, y: 2, w: 24, h: 2 },
    ]
    const fitted = fitLayout(layout, new Map([["a", 16]]), new Set(["c"]))
    expect(fitted).toEqual([
      { i: "a", x: 0, y: 0, w: 18, h: 2 },
      { i: "b", x: 18, y: 0, w: 6, h: 2 },
      { i: "c", x: 0, y: 2, w: 6, h: 2 },
      { i: "d", x: 0, y: 4, w: 24, h: 2 },
    ])
    expect(fitLayout(layout, new Map(), new Set())).toEqual(layout)
  })
})

describe("the request limiter", () => {
  it("runs at most the limit at once, one fewer per reservation", async () => {
    const limiter = createLimiter(2)
    const release = limiter.reserve()
    const started: number[] = []
    const finish: (() => void)[] = []
    const task = (n: number) => () =>
      new Promise<number>((resolve) => {
        started.push(n)
        finish.push(() => resolve(n))
      })
    const first = limiter.run(task(1))
    const second = limiter.run(task(2))
    await Promise.resolve()
    expect(started).toEqual([1])
    release()
    release()
    await vi.waitFor(() => expect(started).toEqual([1, 2]))
    finish.forEach((done) => done())
    expect(await Promise.all([first, second])).toEqual([1, 2])
  })

  it("rejects a queued task when its signal aborts", async () => {
    const limiter = createLimiter(1)
    let finish = () => {}
    const running = limiter.run(
      () => new Promise<void>((resolve) => (finish = resolve))
    )
    const controller = new AbortController()
    const queued = limiter.run(
      () => Promise.resolve("never"),
      controller.signal
    )
    controller.abort(new Error("left"))
    await expect(queued).rejects.toThrow("left")
    await expect(
      limiter.run(() => Promise.resolve(1), controller.signal)
    ).rejects.toThrow("left")
    const plain = new AbortController()
    plain.abort("why")
    await expect(
      limiter.run(() => Promise.resolve(1), plain.signal)
    ).rejects.toThrow("aborted")
    finish()
    await running
    await expect(
      limiter.run(() => Promise.reject(new Error("boom")))
    ).rejects.toThrow("boom")
  })
})

describe("links to tagged dashboards", () => {
  const link = {
    type: "dashboards" as const,
    title: "More",
    tags: ["a", "b"],
    newTab: true,
    tooltip: "Tip",
  }

  it("links every other dashboard with all the tags, by title", () => {
    const listed = [
      { id: "2", title: "Zed", tags: ["a", "b"] },
      { id: "1", title: "Me", tags: ["a", "b"] },
      { id: "3", title: "Alpha", tags: ["a", "b", "c"] },
      { id: "4", title: "Only a", tags: ["a"] },
    ]
    expect(
      taggedLinks(link, listed, "1", {
        from: "now-1h",
        "var-env": ["p", "q"],
        to: undefined,
      })
    ).toEqual([
      {
        title: "Alpha",
        href: "/d/3/alpha?from=now-1h&var-env=p&var-env=q",
        newTab: true,
        tooltip: "Tip",
      },
      {
        title: "Zed",
        href: "/d/2/zed?from=now-1h&var-env=p&var-env=q",
        newTab: true,
        tooltip: "Tip",
      },
    ])
    expect(
      taggedLinks(
        { type: "dashboards", title: "x" },
        listed.slice(0, 1),
        "1",
        {}
      )
    ).toEqual([{ title: "Zed", href: "/d/2/zed", newTab: false }])
  })

  it("asks for at most ten tags", () => {
    const tags = Array.from({ length: 12 }, (_, i) => `t${i}`)
    expect(requestTags({ type: "dashboards", title: "x", tags })).toHaveLength(
      10
    )
    expect(requestTags({ type: "dashboards", title: "x" })).toEqual([])
  })
})

describe("the summary beside the filters", () => {
  it("names the folders on one page and leaves the dashboard count to the pager", () => {
    expect(listSummary(3, 50, 2)).toBe("2 folders")
    expect(listSummary(3, 50, 1)).toBe("1 folder")
  })

  it("says nothing when the list spans pages", () => {
    expect(listSummary(120, 50, 4)).toBeUndefined()
  })

  it("says nothing when no dashboard matches, leaving that to the empty state", () => {
    expect(listSummary(0, 50, 0)).toBeUndefined()
  })
})

describe("the stacked phone grid", () => {
  it("sets stat tiles two across and every other panel full width", () => {
    const tiles = ["a", "b", "c"].map((i, n) => ({
      i,
      x: n * 4,
      y: 0,
      w: 4,
      h: 4,
    }))
    const chart = { i: "chart", x: 0, y: 4, w: 12, h: 8 }
    const minimum = new Map([
      ...tiles.map((tile) => [tile.i, stackedColumns("stat")] as const),
      [chart.i, stackedColumns("timeseries")],
    ])
    const fitted = fitLayout([...tiles, chart], minimum, new Set())
    expect(fitted.map(({ i, x, y, w }) => ({ i, x, y, w }))).toEqual([
      { i: "a", x: 0, y: 0, w: gridColumns / 2 },
      { i: "b", x: gridColumns / 2, y: 0, w: gridColumns / 2 },
      { i: "c", x: 0, y: 4, w: gridColumns },
      { i: "chart", x: 0, y: 8, w: gridColumns },
    ])
  })
})
