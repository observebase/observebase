import { describe, expect, it, vi } from "vitest"

import type { Anchor } from "../anchors"
import { hitTest, locate, reveal, type TableAnchorLayout } from "./anchors"

const pos = { x: 0, y: 0 }

function layout(extra: Partial<TableAnchorLayout> = {}): TableAnchorLayout {
  return {
    body: { width: 300, height: 200 },
    gridBottom: 150,
    header: { y: 0, height: 20 },
    columns: [
      { name: "host", left: 0, width: 100, dimension: true },
      { name: "cpu", left: 100, width: 100, dimension: false },
      { name: "", left: 200, width: 100, dimension: false },
    ],
    rows: [
      { top: 20, height: 20, cells: ["a", "1", "x"] },
      { top: 40, height: 20, cells: ["", "2", ""] },
    ],
    ...extra,
  }
}

describe("table hit test", () => {
  it.each<[string, { x: number; y: number }, Partial<Anchor> | null]>([
    [
      "names a column from its header",
      { x: 150, y: 10 },
      { kind: "column", column: "cpu" },
    ],
    ["finds no column right of the last header", { x: 350, y: 10 }, null],
    [
      "names a row by its dimension and the value under the pointer",
      { x: 150, y: 30 },
      { kind: "row", row: { host: "a" }, shown: "1" },
    ],
    [
      "names a row without the value of a dimension cell",
      { x: 50, y: 30 },
      { kind: "row", row: { host: "a" } },
    ],
    [
      "names a row by every cell when its dimensions are empty",
      { x: 250, y: 50 },
      { kind: "row", row: { host: "", cpu: "2" } },
    ],
    ["finds nothing below the rows", { x: 50, y: 120 }, null],
  ])("%s", (_, point, anchor) => {
    const found = hitTest(layout(), point)
    if (anchor === null) expect(found).toBeNull()
    else expect(found).toMatchObject(anchor)
  })

  it("reads a row without a header and finds nothing for a row without names", () => {
    const headless = layout({ header: null })
    expect(hitTest(headless, { x: 150, y: 10 })).toBeNull()
    expect(hitTest(layout(), { x: 350, y: 10 })).toBeNull()
    expect(
      hitTest(layout({ rows: [{ top: 20, height: 20, cells: [""] }] }), {
        x: 250,
        y: 30,
      })
    ).toMatchObject({ row: { host: "", cpu: "" } })
    expect(hitTest(headless, { x: 150, y: 30 })).toMatchObject({ kind: "row" })
    const unnamed = layout({
      columns: [{ name: "", left: 0, width: 100, dimension: false }],
      rows: [{ top: 20, height: 20, cells: ["a"] }],
    })
    expect(hitTest(unnamed, { x: 50, y: 30 })).toBeNull()
  })
})

describe("table anchors on the drawn table", () => {
  const revealRow = vi.fn()
  const table = layout({
    elsewhere: [{ key: "row-7", cells: ["z", "9", ""] }],
    reveal: revealRow,
  })

  it.each<
    [
      string,
      Anchor,
      { x: number; y: number; width: number; height: number } | null,
    ]
  >([
    [
      "places a column at its header",
      { kind: "column", pos, column: "cpu" },
      { x: 100, y: 0, width: 100, height: 20 },
    ],
    ["finds no unknown column", { kind: "column", pos, column: "mem" }, null],
    [
      "places a row across the table",
      { kind: "row", pos, row: { host: "a" } },
      { x: 0, y: 20, width: 300, height: 20 },
    ],
    [
      "places a cell in its row and column",
      { kind: "cell", pos, row: { host: "a" }, column: "cpu" },
      { x: 100, y: 20, width: 100, height: 20 },
    ],
    [
      "finds no cell of an unknown column",
      { kind: "cell", pos, row: { host: "a" }, column: "mem" },
      null,
    ],
    [
      "points at the grid bottom for a row elsewhere",
      { kind: "row", pos, row: { host: "z" } },
      { x: 0, y: 148, width: 300, height: 2 },
    ],
    [
      "finds no row that is nowhere",
      { kind: "row", pos, row: { host: "q" } },
      null,
    ],
    ["finds nothing for another kind", { kind: "point", pos }, null],
  ])("%s", (_, anchor, rect) => {
    const found = locate(table, anchor)
    if (rect === null) expect(found).toBeNull()
    else
      expect(found).toMatchObject({ x: rect.x, y: rect.y, width: rect.width })
  })

  it("places a column at the top without a header", () => {
    expect(
      locate(layout({ header: null }), { kind: "column", pos, column: "cpu" })
    ).toEqual({
      x: 100,
      y: 0,
      width: 100,
      height: 0,
    })
  })

  it("reveals a row shown elsewhere and nothing else", () => {
    expect(reveal(table, { kind: "row", pos, row: { host: "z" } })).toBe(true)
    expect(revealRow).toHaveBeenCalledWith("row-7")
    expect(reveal(table, { kind: "row", pos, row: { host: "a" } })).toBe(false)
    expect(reveal(table, { kind: "row", pos, row: { host: "q" } })).toBe(false)
    expect(reveal(table, { kind: "column", pos, column: "cpu" })).toBe(false)
    expect(reveal(layout(), { kind: "row", pos, row: { host: "z" } })).toBe(
      false
    )
  })
})
