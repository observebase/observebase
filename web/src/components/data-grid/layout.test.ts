import { describe, expect, it } from "vitest"

import { columnSizing, fillHeight, statusMinWidth } from "./layout"

describe("columnSizing", () => {
  it("leaves room for a footer", () => {
    expect(fillHeight(1000, 100, 52)).toBe(800)
  })

  it("pins an action column to the right at its width", () => {
    expect(columnSizing({ action: true, width: 110 })).toEqual({
      width: 110,
      minWidth: 110,
      pinned: "right",
    })
  })

  it("fixes a flexible action column at its minimum width", () => {
    expect(columnSizing({ action: true, minWidth: 260, flex: 2 })).toEqual({
      width: 260,
      minWidth: 260,
      pinned: "right",
    })
  })

  it("never lets a status column go under the status minimum", () => {
    expect(columnSizing({ status: true })).toEqual({
      flex: 1,
      minWidth: statusMinWidth,
    })
    expect(columnSizing({ status: true, minWidth: 120, flex: 2 })).toEqual({
      flex: 2,
      minWidth: statusMinWidth,
    })
    expect(columnSizing({ status: true, width: 140 })).toEqual({
      width: statusMinWidth,
      minWidth: statusMinWidth,
    })
    expect(columnSizing({ status: true, minWidth: 300 })).toEqual({
      flex: 1,
      minWidth: 300,
    })
  })

  it("keeps a plain column as given", () => {
    expect(columnSizing({ width: 80 })).toEqual({ width: 80 })
    expect(columnSizing({ minWidth: 120, flex: 2 })).toEqual({
      flex: 2,
      minWidth: 120,
    })
  })
})

describe("fillHeight", () => {
  it("fills what is left under the content", () => {
    expect(fillHeight(1000, 100)).toBe(852)
  })

  it("leaves room for a footer", () => {
    expect(fillHeight(1000, 100, 52)).toBe(800)
  })

  it("keeps at least 60% of the viewport when the content above is tall", () => {
    expect(fillHeight(900, 580)).toBe(540)
  })

  it("never goes under the minimum height", () => {
    expect(fillHeight(500, 400)).toBe(384)
  })
})
