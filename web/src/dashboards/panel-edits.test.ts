import { describe, expect, it } from "vitest"

import type { Dashboard, LayoutPanel } from "@/spec"

import { withoutPanel, withResponsive } from "./panel-edits"

function note(id: string): LayoutPanel {
  return {
    id,
    type: "text",
    content: id,
    gridPos: { x: 0, y: 0, w: 12, h: 4 },
  }
}

const top = note("top")
const child = note("child")
const spec: Dashboard = {
  specVersion: "0",
  title: "Checkout",
  time: { from: "now-1h", to: "now" },
  panels: [
    top,
    {
      id: "row",
      type: "row",
      title: "Details",
      collapsed: true,
      gridPos: { x: 0, y: 4, w: 24, h: 1 },
      panels: [child],
    },
  ],
}

describe("panel edits", () => {
  it("fixes a panel's size and makes it responsive again", () => {
    const fixed = withResponsive(spec, "child", false)
    expect(fixed.panels[1]).toMatchObject({
      panels: [{ id: "child", responsive: false }],
    })
    expect(withResponsive(fixed, "child", true)).toEqual(spec)
  })

  it("removes a panel from the dashboard or from its row", () => {
    expect(withoutPanel(spec, "top").panels).toEqual([spec.panels[1]])
    expect(withoutPanel(spec, "child").panels[1]).toMatchObject({ panels: [] })
  })

  it("leaves every other panel the same object, so it does not render again", () => {
    expect(withoutPanel(spec, "child").panels[0]).toBe(top)
  })
})
