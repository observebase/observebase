import { describe, expect, it } from "vitest"

import { dropPlace, type DropRow } from "./row-drop"

const text: DropRow = {
  id: "text",
  pos: 0,
  end: 20,
  rect: { left: 0, top: 0, width: 600, height: 200 },
  cuts: [{ pos: 8, y: 90 }],
}
const left: DropRow = {
  id: "left",
  pos: 20,
  end: 21,
  rect: { left: 0, top: 220, width: 290, height: 100 },
  cuts: [],
}
const right: DropRow = {
  id: "right",
  pos: 21,
  end: 22,
  rect: { left: 310, top: 220, width: 290, height: 100 },
  cuts: [],
}
const rows = [text, left, right]

describe("the place where a dragged row lands", () => {
  it.each([
    ["above the text", { x: 300, y: 10 }, 0],
    ["between two pieces of the text", { x: 300, y: 110 }, 8],
    ["below the text", { x: 300, y: 190 }, 20],
    ["before a block in a shared line", { x: 10, y: 300 }, 20],
    ["after a block in a shared line", { x: 280, y: 230 }, 21],
  ])("is %s", (_, point, pos) => {
    expect(dropPlace(rows, point, "right", 600)?.pos).toBe(pos)
  })

  it("is nowhere on the row itself or outside every row", () => {
    expect(dropPlace(rows, { x: 400, y: 250 }, "right", 600)).toBeNull()
    expect(dropPlace(rows, { x: 400, y: 900 }, "right", 600)).toBeNull()
  })

  it("shows an upright line beside a narrow block and a flat one elsewhere", () => {
    const beside = dropPlace(rows, { x: 10, y: 300 }, "right", 600)?.line
    const between = dropPlace(rows, { x: 300, y: 110 }, "right", 600)?.line
    expect(beside).toMatchObject({ width: 2, height: 100 })
    expect(between).toMatchObject({ width: 600, height: 2, top: 89 })
  })
})
