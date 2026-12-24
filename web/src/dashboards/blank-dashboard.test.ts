import { describe, expect, it } from "vitest"

import type { DataPanel } from "@/spec"

import { appendPanel } from "./append-panel"
import {
  blankDashboardSpec,
  isBlankDashboard,
  replacingPlaceholder,
} from "./blank-dashboard"

const blank = blankDashboardSpec("  Review  ")

const panel = {
  id: "panel",
  type: "timeseries",
  title: "New panel",
  datasource: "prom",
  gridPos: { x: 0, y: 6, w: 12, h: 8 },
  queries: [{ query: "sum(up)" }],
}

function withAppended() {
  return appendPanel(blank, "panel", ({ id, y }): DataPanel => ({
    id,
    type: "timeseries",
    title: "Panel",
    datasource: "prom",
    gridPos: { x: 0, y, w: 12, h: 8 },
    queries: [{ query: "up" }],
  }))
}

describe("blank dashboards", () => {
  it("starts with the placeholder and a trimmed title", () => {
    expect(blank.title).toBe("Review")
    expect(isBlankDashboard(blank)).toBe(true)
  })

  it("stops being blank once the placeholder is edited or joined", () => {
    const edited = blankDashboardSpec("Review")
    const only = edited.panels[0]
    if (only?.type === "text") only.content = "Mine"
    expect(isBlankDashboard(edited)).toBe(false)
    expect(
      isBlankDashboard({ ...blank, panels: [...blank.panels, ...blank.panels] })
    ).toBe(false)
  })

  it("deletes the placeholder and moves the first panel to the top", () => {
    expect(replacingPlaceholder(blank, { upsert: [panel] })).toEqual({
      upsert: [{ ...panel, gridPos: { ...panel.gridPos, y: 0 } }],
      delete: ["how-to-add-panels"],
    })
  })

  it("replaces the placeholder when a panel is appended", () => {
    expect(
      withAppended().panels.map((entry) => [entry.id, entry.gridPos.y])
    ).toEqual([["panel", 0]])
  })

  it("leaves a patch alone on a dashboard that has panels", () => {
    const patch = { upsert: [panel] }
    expect(replacingPlaceholder(withAppended(), patch)).toBe(patch)
  })
})
