import { fireEvent, screen } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import type { DataPanel } from "@/spec"
import { dataPanel, series } from "@/test/panel-frames"
import {
  hitAt,
  renderPanel,
  preparePanelEnvironment,
} from "@/test/panel-render"

preparePanelEnvironment()

const samples = [
  series({ job: "api" }, [1, 2, 2, 3, 3, 3, 9]),
  series({ job: "web" }, [2, 4, 4, 6]),
]

function histogram(extra: Partial<DataPanel> = {}) {
  return dataPanel("histogram", {
    queries: [{ query: "q", legend: "{{job}}" }],
    ...extra,
  })
}

function root(container: HTMLElement) {
  return container.querySelector<HTMLElement>("[data-buckets]")
}

describe("histogram panel", () => {
  it("counts every value into buckets per series", async () => {
    const { view } = await renderPanel(
      histogram({ display: { bucketCount: 4 } }),
      samples
    )
    expect(screen.getByRole("img")).toHaveAccessibleName(
      /^Histogram of 11 values in \d+ buckets$/
    )
    expect(root(view.container)?.dataset.series).toBe("2")
  })

  it.each<[string, Record<string, unknown>]>([
    ["a bucket size and offset", { bucketSize: 2, bucketOffset: 1 }],
    ["combined series", { combine: true }],
    ["stacked series", { stack: "normal" }],
    ["percent stacks", { stack: "percent" }],
    [
      "a right legend table",
      {
        legend: "right",
        legendMode: "table",
        legendValues: ["max"],
        legendSortBy: "max",
        legendSortDesc: true,
      },
    ],
    ["no legend", { legend: "hidden", tooltip: "hidden" }],
  ])(
    "draws %s",
    async (_name, display) => {
      const { view } = await renderPanel(
        histogram({ display, unit: "ms" }),
        samples
      )
      expect(root(view.container)).toBeInTheDocument()
      if (display.combine)
        expect(root(view.container)?.dataset.series).toBe("1")
    },
    20_000
  )

  it("shows the hovered bucket's counts", async () => {
    await renderPanel(
      histogram({
        display: {
          bucketSize: 2,
          tooltip: "all",
          tooltipSort: "desc",
          tooltipHideZeros: true,
          tooltipMaxWidth: 300,
        },
      }),
      samples
    )
    const svg = screen.getByRole("img")
    fireEvent.mouseMove(svg, { clientX: 60, clientY: 100 })
    expect(screen.getByRole("tooltip")).toHaveTextContent(/api/)
    fireEvent.mouseLeave(svg)
    expect(screen.queryByRole("tooltip")).toBeNull()
  })

  it("publishes bucket anchors", async () => {
    const { store } = await renderPanel(histogram(), samples)
    expect(
      await hitAt("histogram", store, { x: 100, y: 150 })
    ).not.toBeUndefined()
  })
})
