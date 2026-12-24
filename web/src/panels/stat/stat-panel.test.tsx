import { screen, within } from "@testing-library/react"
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
  { value: 3, color: "warning" },
  { value: 10, color: "critical" },
]
const two = [
  series({ job: "api" }, [1, 2, 3, 4]),
  series({ job: "web" }, [4, 3, 2, 1]),
]

function stat(extra: Partial<DataPanel> = {}) {
  return dataPanel("stat", { thresholds, ...extra })
}

function tiles() {
  return screen
    .getAllByRole("group")
    .filter((tile) => tile.hasAttribute("data-stat-tile"))
}

describe("stat panel", () => {
  it("shows the last value of each series with its threshold word", async () => {
    await renderPanel(
      stat({ queries: [{ query: "q", legend: "{{job}}" }] }),
      two
    )
    expect(tiles().map((tile) => tile.getAttribute("aria-label"))).toEqual([
      "api: 4, Warning",
      "web: 1, OK",
    ])
    expect(tiles().map((tile) => tile.dataset.threshold)).toEqual([
      "warning",
      "ok",
    ])
    expect(within(tiles()[0]!).getByText("Warning")).toBeInTheDocument()
  })

  it.each<[string, Record<string, unknown>, string]>([
    ["the mean", { reduce: "mean" }, "2.5"],
    ["the max", { reduce: "max" }, "4"],
    ["the first", { reduce: "first" }, "1"],
    ["the count", { reduce: "count" }, "4"],
  ])("reduces to %s", async (_name, display, text) => {
    await renderPanel(stat({ display }), [two[0]!])
    expect(
      screen.getByText(text, { selector: "[data-stat-value]" })
    ).toBeInTheDocument()
  })

  it.each<[string, Record<string, unknown>]>([
    ["background colour", { colorMode: "background", graphStyle: "line" }],
    ["no colour and no graph", { colorMode: "none", graph: false }],
    ["names only", { textMode: "name" }],
    [
      "value and name side by side",
      {
        textMode: "valueAndName",
        orientation: "horizontal",
        wideLayout: false,
      },
    ],
    ["nothing but colour", { textMode: "none", justify: "center" }],
    [
      "vertical tiles with sizes",
      {
        orientation: "vertical",
        titleSize: 12,
        valueSize: 30,
        percentSize: 10,
      },
    ],
    ["percent change", { percentChange: true }],
    [
      "inverted percent change",
      { percentChange: true, percentChangeColor: "inverted" },
    ],
    [
      "percent change in the value colour",
      { percentChange: true, percentChangeColor: "value" },
    ],
  ])("renders %s", async (_name, display) => {
    await renderPanel(stat({ display, unit: "bytes" }), two)
    expect(tiles()).toHaveLength(2)
    for (const tile of tiles())
      expect(tile.dataset.colorMode).toBe(display.colorMode ?? "value")
  })

  it("shows the change since the first value", async () => {
    await renderPanel(stat({ display: { percentChange: true } }), [two[0]!])
    const change = document.querySelector<HTMLElement>("[data-stat-change]")
    expect(change?.dataset.direction).toBe("up")
    expect(change).toHaveTextContent("300%")
  })

  it("shows every row of a table when asked, limited and filtered", async () => {
    await renderPanel(
      stat({ display: { allValues: true, limit: 2, fields: "/cpu/" } }),
      [
        frame([
          str("host", ["a", "b", "c"]),
          num("cpu", [1, 2, 3]),
          num("mem", [7, 8, 9]),
        ]),
      ]
    )
    expect(tiles()).toHaveLength(2)
  })

  it("maps values to text and colour", async () => {
    await renderPanel(
      stat({
        mappings: [
          { value: "1", text: "down", color: "critical" },
          { range: [2, 5], text: "degraded" },
          { special: "null", text: "missing" },
        ],
      }),
      [
        series({}, [4, 1]),
        series({ job: "b" }, [null]),
        series({ job: "c" }, [3]),
      ]
    )
    expect(screen.getAllByText("down").length).toBeGreaterThan(0)
    expect(screen.getAllByText("degraded").length).toBeGreaterThan(0)
  })

  it("shows the no value text when there is no data", async () => {
    await renderPanel(stat({ noValue: "Nothing yet" }), [
      series({}, [null, null]),
    ])
    expect(screen.getByText("Nothing yet")).toBeInTheDocument()
  })

  it("links the value when the field has one link", async () => {
    await renderPanel(
      stat({
        links: [
          {
            title: "Details",
            url: "https://example.com/${__value.raw}",
            newTab: true,
          },
        ],
      }),
      [two[0]!]
    )
    expect(
      screen.getByRole("link", { name: /Details \(opens in new tab\)/ })
    ).toHaveAttribute("href", "https://example.com/4")
  })

  it("draws a sparkline and publishes value anchors", async () => {
    const { store } = await renderPanel(stat(), two)
    expect(document.querySelectorAll("polyline")).toHaveLength(2)
    expect(await hitAt("stat", store, { x: 100, y: 100 })).toEqual(
      expect.objectContaining({ kind: "value" })
    )
  })
})
