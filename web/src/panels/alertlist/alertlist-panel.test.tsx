import { screen, within } from "@testing-library/react"
import { describe, expect, it, vi } from "vitest"

import { dataPanel, minute, series, t0 } from "@/test/panel-frames"
import {
  anchorsOf,
  hitAt,
  renderPanel,
  preparePanelEnvironment,
} from "@/test/panel-render"

import { prepareFrames } from "../transforms"
import type { AlertAnchorLayout } from "./anchors"
import { activeFor, alertModel, missingAlertsReason } from "./alert-model"

preparePanelEnvironment()

function alert(
  name: string,
  state: string,
  labels: Record<string, string> = {}
) {
  return series({ alertname: name, alertstate: state, ...labels }, [1], {
    name: "ALERTS",
  })
}

function since(name: string, at: number, labels: Record<string, string> = {}) {
  return series({ alertname: name, ...labels }, [null, at / 1000], {
    name: "ALERTS_FOR_STATE",
  })
}

const firing = [
  alert("DiskFull", "firing", { severity: "warning", instance: "b" }),
  alert("HighLatency", "firing", { severity: "critical", instance: "a" }),
  alert("CpuHot", "pending", { severity: "info" }),
  alert("HighLatency", "firing", { severity: "critical", instance: "a" }),
  alert("Ignored", "inactive"),
  since("HighLatency", t0 - 90 * minute, {
    severity: "critical",
    instance: "a",
  }),
  since("DiskFull", t0 + 50 * minute, { severity: "warning", instance: "b" }),
]

function alerts(display: Record<string, unknown> = {}) {
  return dataPanel("alertlist", { display })
}

function names() {
  return within(screen.getByRole("list", { name: "Alerts" }))
    .getAllByRole("listitem")
    .map((row) => row.textContent)
}

describe("alert list panel", () => {
  it("lists firing and pending alerts with their labels and how long they have been active", async () => {
    await renderPanel(alerts(), firing)
    expect(names()).toEqual([
      "PendingCpuHotinfo",
      "FiringDiskFullwarninginstance=bfor 10m",
      "FiringHighLatencycriticalinstance=afor 2h",
    ])
  })

  it.each([
    ["alphaDesc", ["HighLatency", "DiskFull", "CpuHot"]],
    ["importance", ["HighLatency", "DiskFull", "CpuHot"]],
    ["timeAsc", ["HighLatency", "DiskFull", "CpuHot"]],
    ["timeDesc", ["DiskFull", "HighLatency", "CpuHot"]],
  ])("sorts by %s", (sort, order) => {
    const model = alertModel(
      prepareFrames(alerts(), firing),
      { sort },
      t0 + 60 * minute
    )
    expect(model.alerts.map((item) => item.name)).toEqual(order)
  })

  it("shows how many alerts a limit leaves out", async () => {
    await renderPanel(alerts({ limit: 2 }), firing)
    expect(names()).toHaveLength(2)
    expect(screen.getByText("Showing 2 of 3.")).toBeInTheDocument()
  })

  it("counts firing and pending alerts in stat view", async () => {
    const { view } = await renderPanel(alerts({ viewMode: "stat" }), firing)
    expect(
      view.container.querySelector('[data-state="firing"]')
    ).toHaveTextContent("2Firing")
    expect(
      view.container.querySelector('[data-state="pending"]')
    ).toHaveTextContent("1Pending")
  })

  it.each([
    ["no alerts", [alert("Quiet", "inactive")], "No firing or pending alerts."],
    [
      "a query on something else",
      [series({ job: "api" }, [1])],
      missingAlertsReason,
    ],
  ])("explains %s", async (_name, frames, text) => {
    await renderPanel(alerts(), frames)
    expect(screen.getByText(text)).toBeInTheDocument()
  })

  it("anchors a row by its alert's labels", async () => {
    const { store } = await renderPanel(alerts(), firing)
    expect(await hitAt("alertlist", store, { x: 10, y: 10 })).toEqual(
      expect.objectContaining({ kind: "row", row: { alertname: "CpuHot" } })
    )
  })
})

describe("alert anchors", () => {
  const rect = { x: 0, y: 0, width: 100, height: 20 }
  const reveal = vi.fn()
  const layout: AlertAnchorLayout = {
    body: { width: 100, height: 100 },
    rows: [{ rect, alert: { name: "Shown", labels: [["instance", "a"]] } }],
    elsewhere: [{ key: "k", name: "Hidden", labels: [] }],
    reveal,
  }
  const pos = { x: 0, y: 0 }

  it("locates shown and scrolled-away rows and reveals the latter", async () => {
    const anchors = await anchorsOf("alertlist")
    expect(anchors.hitTest(layout, { x: 50, y: 50 })).toBeNull()
    expect(
      anchors.locate(layout, { kind: "row", pos, row: { alertname: "Shown" } })
    ).toEqual(rect)
    expect(
      anchors.locate(layout, { kind: "row", pos, row: { alertname: "Hidden" } })
    ).toEqual(expect.objectContaining({ y: expect.any(Number) as number }))
    expect(
      anchors.locate(layout, { kind: "row", pos, row: { alertname: "Gone" } })
    ).toBeNull()
    expect(anchors.locate(layout, { kind: "time", pos, from: "x" })).toBeNull()
    expect(
      anchors.reveal(layout, {
        kind: "row",
        pos,
        row: { alertname: "Hidden" },
      })
    ).toBe(true)
    expect(reveal).toHaveBeenCalledWith("k")
  })

  it.each([
    [5_000, "for 5s"],
    [5 * minute, "for 5m"],
    [5 * 60 * minute, "for 5h"],
    [50 * 60 * minute, "for 2d"],
    [-1, "for 0s"],
  ])("says %d ms is %s", (ms, text) => {
    expect(activeFor(0, ms)).toBe(text)
  })
})
