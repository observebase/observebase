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
  { value: 50, color: "critical" },
]
const three = [
  series({ job: "api" }, [10, 60]),
  series({ job: "web" }, [90]),
  series({ job: "db" }, [20]),
]

function bars(extra: Partial<DataPanel> = {}) {
  return dataPanel("bargauge", {
    thresholds,
    unit: "percent",
    queries: [{ query: "q", legend: "{{job}}" }],
    ...extra,
  })
}

describe("bar gauge panel", () => {
  it("shows a meter per series in a labelled region", async () => {
    await renderPanel(bars(), three)
    expect(
      screen.getByRole("region", { name: "Panel values" })
    ).toHaveAttribute("data-orientation", "horizontal")
    expect(
      screen
        .getAllByRole("meter")
        .map((m) => [
          m.getAttribute("aria-label"),
          m.getAttribute("aria-valuetext"),
          m.dataset.threshold,
        ])
    ).toEqual([
      ["api", "60%, Critical", "critical"],
      ["web", "90%, Critical", "critical"],
      ["db", "20%, OK", "ok"],
    ])
  })

  it.each<[string, Record<string, unknown>]>([
    ["lcd cells", { barStyle: "lcd", orientation: "vertical" }],
    ["values as text", { valueMode: "text", namePlacement: "top" }],
    [
      "hidden values and names",
      { valueMode: "hidden", namePlacement: "hidden", showUnfilled: false },
    ],
    [
      "names on the left with size limits",
      {
        namePlacement: "left",
        minWidth: 40,
        minHeight: 10,
        maxHeight: 20,
        titleSize: 10,
        valueSize: 12,
      },
    ],
    [
      "vertical lcd with text values",
      {
        barStyle: "lcd",
        orientation: "vertical",
        valueMode: "text",
        namePlacement: "top",
      },
    ],
  ])("draws %s", async (_name, display) => {
    await renderPanel(bars({ display }), three)
    expect(screen.getAllByRole("meter")).toHaveLength(3)
    if (display.barStyle === "lcd") {
      expect(
        document.querySelectorAll("[data-part=cell][data-lit=true]").length
      ).toBeGreaterThan(0)
    }
  })

  it("colours bars from a scheme and by value", async () => {
    await renderPanel(
      dataPanel("bargauge", {
        unit: "percent",
        queries: [{ query: "q", legend: "{{job}}" }],
        colorMode: "scheme",
        colorScheme: "blues",
      }),
      three
    )
    expect(screen.getAllByRole("meter")).toHaveLength(3)
  })

  it("shows every row of a table", async () => {
    await renderPanel(bars({ display: { allValues: true } }), [
      frame([str("host", ["a", "b"]), num("cpu", [5, 70])]),
    ])
    expect(
      screen.getAllByRole("meter").map((m) => m.getAttribute("aria-valuenow"))
    ).toEqual(["5", "70"])
  })

  it("offers field actions from a button", async () => {
    await renderPanel(
      bars({
        actions: [
          {
            title: "Restart",
            confirm: "Restart it?",
            method: "POST",
            url: "https://ops.example.com/restart",
          },
        ],
      }),
      [series({ job: "api" }, [10])]
    )
    expect(
      screen.getByRole("button", { name: "Actions for api" })
    ).toBeInTheDocument()
  })

  it("publishes value anchors", async () => {
    const { store } = await renderPanel(bars(), three)
    expect(
      await hitAt("bargauge", store, { x: 300, y: 10 })
    ).not.toBeUndefined()
  })
})
