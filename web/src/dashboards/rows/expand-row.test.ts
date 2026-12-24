import { afterEach, describe, expect, it } from "vitest"

import type { Dashboard } from "@/spec"

import { expandRowOf } from "./expand-row"
import { useRowStore } from "./row-store"

const spec: Dashboard = {
  specVersion: "0",
  title: "Checkout",
  time: { from: "now-1h", to: "now" },
  panels: [
    {
      id: "top",
      type: "text",
      title: "Notes",
      gridPos: { x: 0, y: 0, w: 12, h: 4 },
      content: "",
    },
    {
      id: "r1",
      type: "row",
      title: "Details",
      collapsed: true,
      gridPos: { x: 0, y: 4, w: 24, h: 1 },
      panels: [
        {
          id: "inner",
          type: "text",
          title: "Inner",
          gridPos: { x: 0, y: 5, w: 12, h: 4 },
          content: "",
        },
      ],
    },
  ],
}

const collapsed = () => useRowStore.getState().collapsed["dash1"]

afterEach(() => useRowStore.setState({ collapsed: {} }))

describe("expandRowOf", () => {
  it("opens the collapsed row that holds the panel and leaves it open", () => {
    expandRowOf(spec, "dash1", "inner")
    expect(collapsed()).toEqual({ r1: false })
    expandRowOf(spec, "dash1", "inner")
    expect(collapsed()).toEqual({ r1: false })
  })

  it("changes nothing for a panel outside a row or one that is gone", () => {
    expandRowOf(spec, "dash1", "top")
    expandRowOf(spec, "dash1", "missing")
    expect(collapsed()).toBeUndefined()
  })
})
