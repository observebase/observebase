import { describe, expect, it } from "vitest"

import type { Dashboard, DataPanel, RowPanel } from "@/spec"

import { ALL } from "../search"
import {
  expandLayout,
  type ExpandInput,
  type LayoutItem,
} from "./expand-layout"

function stat(
  id: string,
  y: number,
  partial: Partial<DataPanel> = {}
): DataPanel {
  return {
    id,
    type: "stat",
    title: `${id} $host`,
    gridPos: { x: 0, y, w: 12, h: 2 },
    datasource: "prom",
    queries: [{ query: "up" }],
    ...partial,
  }
}

function row(
  id: string,
  y: number,
  panels: DataPanel[],
  partial: Partial<RowPanel> = {}
): RowPanel {
  return {
    id,
    type: "row",
    title: `Row $host`,
    gridPos: { x: 0, y, w: 24, h: 1 },
    panels,
    ...partial,
  }
}

function expand(
  panels: Dashboard["panels"],
  partial: Partial<ExpandInput> = {}
) {
  return expandLayout({
    spec: {
      specVersion: "0",
      title: "D",
      time: { from: "now-1h", to: "now" },
      panels,
    },
    collapsed: {},
    selections: { host: ["a", "b", "c"] },
    values: () => undefined,
    editing: false,
    ...partial,
  })
}

const brief = (items: LayoutItem[]) =>
  items.map((item) => [
    item.key,
    item.kind === "note"
      ? item.text
      : item.kind === "row"
        ? item.title
        : item.title,
    item.gridPos,
  ])

describe("expanding the layout", () => {
  it("repeats a panel across the selected values, four per line by default", () => {
    expect(
      brief(expand([stat("s", 0, { repeat: "host" }), stat("t", 2)]))
    ).toEqual([
      ["s", "s a", { x: 0, y: 0, w: 8, h: 2 }],
      ["s__1", "s b", { x: 8, y: 0, w: 8, h: 2 }],
      ["s__2", "s c", { x: 16, y: 0, w: 8, h: 2 }],
      ["t", "t a, b, c", { x: 0, y: 2, w: 12, h: 2 }],
    ])
  })

  it("stacks vertical repeats and pushes later panels down", () => {
    const items = expand([
      stat("s", 0, { repeat: "host", repeatDirection: "v" }),
      stat("t", 2),
    ])
    expect(items.map((item) => item.gridPos.y)).toEqual([0, 2, 4, 6])
  })

  it("repeats every value of All up to the clone limit", () => {
    const many = Array.from({ length: 60 }, (_, i) => `h${i}`)
    const items = expand([stat("s", 0, { repeat: "host", maxPerRow: 2 })], {
      selections: { host: [ALL] },
      values: () => many,
    })
    expect(items).toHaveLength(51)
    expect(items.at(-1)).toMatchObject({
      kind: "note",
      text: "Showing the first 50 of 60 values.",
      gridPos: { y: 50 },
    })
  })

  it("does not repeat while editing or without values", () => {
    expect(
      expand([stat("s", 0, { repeat: "host" })], { editing: true })
    ).toHaveLength(1)
    expect(
      expand([stat("s", 0, { repeat: "host" })], {
        selections: { host: [ALL] },
      })
    ).toHaveLength(1)
    expect(expand([stat("s", 0, { repeat: "env" })])).toHaveLength(1)
  })

  it("hides a collapsed row's panels and follows the viewer's toggles", () => {
    const panels = [
      row("r", 0, [stat("s", 1)], { collapsed: true }),
      stat("t", 1),
    ]
    expect(brief(expand(panels))).toEqual([
      ["r", "Row a, b, c", { x: 0, y: 0, w: 24, h: 1 }],
      ["t", "t a, b, c", { x: 0, y: 1, w: 12, h: 2 }],
    ])
    expect(
      expand(panels, { collapsed: { r: false } }).map((item) => item.key)
    ).toEqual(["r", "s", "t"])
    expect(
      expand(panels, { collapsed: { r: false }, editing: true }).map(
        (item) => item.key
      )
    ).toEqual(["r", "t"])
  })

  it("repeats a row with its panels for each value", () => {
    const many = ["a", "b", "c"]
    const items = expand(
      [row("r", 0, [stat("s", 1)], { repeat: "host" }), stat("t", 3)],
      {
        selections: { host: many },
      }
    )
    expect(brief(items)).toEqual([
      ["r", "Row a", { x: 0, y: 0, w: 24, h: 1 }],
      ["s", "s a", { x: 0, y: 1, w: 12, h: 2 }],
      ["r__r1", "Row b", { x: 0, y: 3, w: 24, h: 1 }],
      ["s__r1", "s b", { x: 0, y: 4, w: 12, h: 2 }],
      ["r__r2", "Row c", { x: 0, y: 6, w: 24, h: 1 }],
      ["s__r2", "s c", { x: 0, y: 7, w: 12, h: 2 }],
      ["t", "t a, b, c", { x: 0, y: 9, w: 12, h: 2 }],
    ])
    expect(
      items
        .filter((item) => item.kind === "panel" && item.first)
        .map((item) => item.key)
    ).toEqual(["s", "t"])
  })

  it("notes the values left out of a repeated row", () => {
    const many = Array.from({ length: 51 }, (_, i) => `h${i}`)
    const items = expand([row("r", 0, [], { repeat: "host" })], {
      selections: { host: many },
    })
    expect(items.at(-1)).toMatchObject({
      kind: "note",
      key: "r__note",
      gridPos: { y: 50 },
    })
  })
})
