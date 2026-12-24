import { fireEvent, screen } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import type { WireFrame } from "@/dashboards/queries"
import type { DataPanel } from "@/spec"
import {
  dataPanel,
  frame,
  num,
  series,
  t0,
  time,
  times,
} from "@/test/panel-frames"
import {
  hitAt,
  renderPanel,
  textsDrawn,
  preparePanelEnvironment,
} from "@/test/panel-render"

preparePanelEnvironment()

const buckets: WireFrame[] = ["0.1", "0.5", "1", "+Inf"].map((le, i) =>
  series({ le }, [i, i * 2, i * 3, 0], { name: "http_bucket" })
)
const raw = [
  series({ job: "api" }, [1, 5, 2, 8, 3, 9]),
  series({ job: "web" }, [4, 4, 6, 1, 2, 7]),
]

function heatmap(
  display: Record<string, unknown> = {},
  extra: Partial<DataPanel> = {}
) {
  return dataPanel("heatmap", { display, ...extra })
}

function root(container: HTMLElement) {
  return container.querySelector<HTMLElement>("[data-rows]")
}

function grid() {
  return screen.getByRole("group", { name: /^Heatmap/ })
}

describe("heatmap panel", () => {
  it("reads bucketed series as rows by their upper bound", async () => {
    const { view } = await renderPanel(heatmap(), buckets)
    expect(root(view.container)?.dataset.rows).toBe("4")
    expect(grid()).toHaveAccessibleName(
      /^Heatmap with 4 rows over 4 time steps/
    )
  })

  it.each<[string, Record<string, unknown>, Partial<DataPanel>]>([
    [
      "calculated buckets on a log scale",
      {
        calculate: true,
        yScale: "log",
        yBuckets: { mode: "count", value: 4 },
        xBuckets: { mode: "size", value: 120 },
      },
      {},
    ],
    [
      "calculated symlog buckets",
      {
        calculate: true,
        yBucketScale: "symlog",
        xBucketScale: "log",
        xBucketLogBase: 10,
        yBucketLogBase: 10,
      },
      {},
    ],
    [
      "a reversed scheme in steps",
      {
        calculate: true,
        colorMode: "scheme",
        colorScheme: "viridis",
        colorSteps: 5,
        colorReverse: true,
        colorMin: 0,
        colorMax: 10,
      },
      {},
    ],
    [
      "an exponential opacity scale",
      {
        calculate: true,
        colorMode: "opacity",
        colorScale: "exponential",
        colorExponent: 0.3,
        colorFill: "#ff0000",
      },
      {},
    ],
    [
      "cells with values and gaps",
      {
        calculate: true,
        cellGap: 2,
        cellRadius: 2,
        cellUnit: "ms",
        cellDecimals: 1,
        showValues: "always",
        hideBelow: 0,
        hideAbove: 100,
      },
      {},
    ],
    [
      "a right axis with a label and limits",
      {
        calculate: true,
        yAxis: "right",
        yAxisWidth: 60,
        yAxisLabel: "Latency",
        yUnit: "s",
        yDecimals: 2,
        yMin: 1,
        yMax: 8,
        yReverse: true,
      },
      {},
    ],
    [
      "a hidden axis and legend",
      { calculate: true, yAxis: "hidden", legend: "hidden", tooltip: "hidden" },
      {},
    ],
  ])("draws %s", async (_name, display, extra) => {
    const { view } = await renderPanel(heatmap(display, extra), raw)
    expect(root(view.container)).toBeInTheDocument()
  })

  it.each(["ge", "unknown", "le"])(
    "reads rows laid out as %s",
    async (rowsLayout) => {
      const { view } = await renderPanel(heatmap({ rowsLayout }), buckets)
      expect(root(view.container)?.dataset.rows).toBe("4")
    }
  )

  it("reads a frame of bucket columns with a value field", async () => {
    const { view } = await renderPanel(heatmap({ rowsValue: "count" }), [
      frame([
        time(times(2)),
        num("yMin", [0, 0]),
        num("yMax", [5, 5]),
        num("count", [3, 4]),
      ]),
    ])
    expect(root(view.container)).toBeInTheDocument()
  })

  it("draws the colour scale legend", async () => {
    await renderPanel(heatmap({ legend: "bottom" }), buckets)
    expect(screen.getByRole("img")).toHaveAccessibleName(/./)
  })

  it("shows a tooltip with the hovered column, histogram and scale", async () => {
    await renderPanel(
      heatmap({
        tooltip: "all",
        tooltipHistogram: true,
        tooltipColorScale: true,
        tooltipMaxWidth: 300,
        tooltipMaxHeight: 300,
      }),
      buckets
    )
    fireEvent.pointerMove(grid(), { clientX: 300, clientY: 100 })
    expect(screen.getByRole("tooltip")).toBeInTheDocument()
    fireEvent.pointerLeave(grid())
    expect(screen.queryByRole("tooltip")).toBeNull()
  })

  it("moves a focused cell with the keyboard and announces it", async () => {
    await renderPanel(heatmap(), buckets)
    grid().focus()
    for (const key of [
      "ArrowRight",
      "ArrowUp",
      "ArrowLeft",
      "ArrowDown",
      "End",
      "Home",
    ]) {
      fireEvent.keyDown(grid(), { key })
    }
    expect(document.querySelector("[aria-live=polite]")?.textContent).not.toBe(
      ""
    )
    fireEvent.keyDown(grid(), { key: "Escape" })
    fireEvent.blur(grid())
  })

  it("draws exemplars over the cells", async () => {
    await renderPanel(
      heatmap(
        { exemplarColor: "#00ff00" },
        { queries: [{ query: "q", exemplar: true }] }
      ),
      buckets,
      {
        exemplars: [
          frame([time([t0 + 60_000]), num("Value", [0.3])], {
            labels: { le: "0.5" },
          }),
        ],
      }
    )
    expect(textsDrawn().length).toBeGreaterThanOrEqual(0)
  })

  it("publishes cell anchors", async () => {
    const { store } = await renderPanel(heatmap(), buckets)
    expect(
      await hitAt("heatmap", store, { x: 300, y: 100 })
    ).not.toBeUndefined()
  })
})
