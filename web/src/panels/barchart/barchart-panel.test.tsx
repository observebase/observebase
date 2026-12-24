import { fireEvent, screen } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import type { DataPanel } from "@/spec"
import { dataPanel, frame, num, series, str } from "@/test/panel-frames"
import {
  hitAt,
  renderPanel,
  preparePanelEnvironment,
} from "@/test/panel-render"

preparePanelEnvironment()

const table = [
  frame([
    str("region", ["north", "south", "east"]),
    num("sales", [10, 25, 5]),
    num("returns", [1, 3, null]),
  ]),
]

function bars(extra: Partial<DataPanel> = {}) {
  return dataPanel("barchart", { datasource: "pg", ...extra })
}

function root(container: HTMLElement) {
  return container.querySelector<HTMLElement>("[data-categories]")
}

describe("bar chart panel", () => {
  it("draws a group of bars per category", async () => {
    const { view } = await renderPanel(bars(), table)
    expect(screen.getByRole("img")).toHaveAccessibleName(
      "Bar chart of 3 categories and 2 series"
    )
    expect(root(view.container)?.dataset.orientation).toBe("vertical")
    expect(view.container.querySelectorAll("rect[data-series]")).toHaveLength(5)
    expect(screen.getByText("north")).toBeInTheDocument()
  })

  it.each<[string, Record<string, unknown>, Partial<DataPanel>]>([
    [
      "horizontal bars with values",
      { orientation: "horizontal", showValues: "always", valueSize: 10 },
      {},
    ],
    ["stacked bars", {}, { stack: "normal" }],
    ["percent stacks", {}, { stack: "percent" }],
    [
      "rotated, spaced and shortened ticks",
      { xTickRotation: -45, xTickSpacing: 100, xTickMaxLength: 3 },
      {},
    ],
    [
      "rounded thin bars",
      { barRadius: 0.3, barWidth: 0.5, groupWidth: 0.5, showValues: "never" },
      {},
    ],
    [
      "bars coloured by a field",
      { colorByField: "sales" },
      { colorMode: "scheme", colorScheme: "reds" },
    ],
    [
      "a legend table on the right",
      {
        legend: "right",
        legendMode: "table",
        legendValues: ["sum"],
        legendSortBy: "sum",
        legendSortDesc: true,
        legendWidth: 150,
      },
      {},
    ],
    [
      "no legend",
      { legend: "hidden", tooltip: "hidden", fullHighlight: true },
      {},
    ],
    [
      "a labelled value axis on the right with a border",
      { showValues: "always" },
      {
        axis: "right",
        axisLabel: "USD",
        axisBorder: true,
        axisColor: "series",
      },
    ],
    [
      "horizontal bars with a labelled right axis and values inside",
      {
        orientation: "horizontal",
        showValues: "always",
        valuePosition: "inside",
      },
      { axis: "right", axisLabel: "USD", axisBorder: true, axisWidth: 60 },
    ],
    [
      "horizontal bars with a labelled left axis",
      { orientation: "horizontal", xTickRotation: 45 },
      { axisLabel: "USD", axisBorder: true },
    ],
    [
      "a hidden value axis",
      { xTickRotation: 30 },
      { axis: "hidden", axisLabel: "USD", axisBorder: true },
    ],
    ["a log scale", {}, { scale: "log", logBase: 2 }],
    ["a symlog scale", {}, { scale: "symlog", linearThreshold: 2 }],
    [
      "dashed threshold lines over bands",
      {},
      {
        thresholdsStyle: "dashed+area",
        thresholds: [{ color: "ok" }, { value: 20, color: "critical" }],
      },
    ],
    [
      "horizontal threshold lines",
      { orientation: "horizontal" },
      {
        thresholdsStyle: "line+area",
        thresholds: [{ color: "ok" }, { value: 20, color: "critical" }],
      },
    ],
    [
      "thresholds colouring",
      {},
      {
        colorMode: "thresholds",
        thresholds: [{ color: "ok" }, { value: 20, color: "critical" }],
      },
    ],
  ])(
    "draws %s",
    async (_name, display, extra) => {
      const { view } = await renderPanel(
        bars({ display, unit: "currencyUSD", ...extra }),
        table
      )
      expect(root(view.container)?.dataset.categories).toBe("3")
    },
    20_000
  )

  it("uses a named x field and draws time categories", async () => {
    await renderPanel(bars({ display: { xField: "Time" } }), [
      series({ job: "a" }, [1, 2, 3]),
    ])
    expect(screen.getByRole("img")).toHaveAccessibleName(
      "Bar chart of 3 categories and 1 series"
    )
  })

  it("shows the hovered category in a tooltip", async () => {
    await renderPanel(
      bars({
        display: {
          tooltip: "all",
          fullHighlight: true,
          tooltipHideZeros: true,
          tooltipSort: "asc",
        },
      }),
      table
    )
    const svg = screen.getByRole("img")
    fireEvent.mouseMove(svg, { clientX: 300, clientY: 150 })
    expect(screen.getByRole("tooltip")).toHaveTextContent(/sales/)
    fireEvent.mouseLeave(svg)
    expect(screen.queryByRole("tooltip")).toBeNull()
  })

  it("explains when there is no category field", async () => {
    await renderPanel(bars(), [frame([num("only", [1, 2])])])
    expect(document.body).toHaveTextContent(/./)
  })

  it("publishes bar anchors", async () => {
    const { store } = await renderPanel(bars(), table)
    expect(
      await hitAt("barchart", store, { x: 300, y: 250 })
    ).not.toBeUndefined()
  })
})
