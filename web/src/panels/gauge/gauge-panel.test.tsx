import { screen } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import type { DataPanel } from "@/spec"
import { dataPanel, frame, num, series, str } from "@/test/panel-frames"
import {
  hitAt,
  renderPanel,
  preparePanelEnvironment,
} from "@/test/panel-render"

preparePanelEnvironment()

const thresholds: NonNullable<DataPanel["thresholds"]> = [
  { color: "ok" },
  { value: 50, color: "warning" },
  { value: 80, color: "#ff0000" },
]

function gauge(extra: Partial<DataPanel> = {}) {
  return dataPanel("gauge", { thresholds, unit: "percent", ...extra })
}

describe("gauge panel", () => {
  it("shows each series as a meter with its threshold word", async () => {
    await renderPanel(gauge({ queries: [{ query: "q", legend: "{{job}}" }] }), [
      series({ job: "api" }, [10, 60]),
      series({ job: "web" }, [90]),
      series({ job: "db" }, [20]),
    ])
    const meters = screen.getAllByRole("meter")
    expect(meters.map((m) => m.getAttribute("aria-valuetext"))).toEqual([
      "60%, Warning",
      "90%, 80%",
      "20%, OK",
    ])
    expect(meters.map((m) => m.dataset.threshold)).toEqual([
      "warning",
      "custom",
      "ok",
    ])
    expect(meters[0]).toHaveAttribute("aria-valuemax", "100")
  })

  it("draws threshold labels and keeps the range from the field", async () => {
    await renderPanel(
      gauge({
        min: 0,
        max: 200,
        display: {
          thresholdLabels: true,
          thresholdMarkers: true,
          titleSize: 10,
          valueSize: 20,
        },
      }),
      [series({ job: "api" }, [150])]
    )
    expect(screen.getByRole("meter")).toHaveAttribute("aria-valuemax", "200")
    expect(
      document.querySelectorAll("[data-threshold-label]").length
    ).toBeGreaterThan(0)
  })

  it("uses percentage thresholds and no markers", async () => {
    await renderPanel(
      gauge({
        thresholdMode: "percentage",
        unit: "bytes",
        fieldMinMax: true,
        display: { thresholdMarkers: false },
      }),
      [series({ job: "a" }, [10, 100]), series({ job: "b" }, [30])]
    )
    expect(screen.getAllByRole("meter").map((m) => m.dataset.markers)).toEqual([
      "false",
      "false",
    ])
  })

  it("shows every row with a minimum tile size", async () => {
    await renderPanel(
      gauge({
        display: { allValues: true, minWidth: 80, minHeight: 80, limit: 5 },
      }),
      [frame([str("host", ["a", "b"]), num("load", [30, 95])])]
    )
    expect(screen.getAllByRole("meter")).toHaveLength(2)
  })

  it("maps a value to text and links it", async () => {
    await renderPanel(
      dataPanel("gauge", {
        unit: "percent",
        mappings: [{ value: "1", text: "Up" }],
        links: [{ title: "Open", url: "/d/x?v=${__value.raw}" }],
      }),
      [series({}, [1])]
    )
    expect(screen.getByText("Up")).toBeInTheDocument()
    expect(screen.getByRole("link", { name: /Open/ })).toHaveAttribute(
      "href",
      "/d/x?v=1"
    )
  })

  it("publishes value anchors", async () => {
    const { store } = await renderPanel(gauge(), [series({ job: "api" }, [10])])
    expect(await hitAt("gauge", store, { x: 300, y: 150 })).toEqual(
      expect.objectContaining({ kind: "value" })
    )
  })
})
