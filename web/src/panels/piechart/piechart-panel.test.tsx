import { fireEvent, screen, within } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import type { DataPanel } from "@/spec"
import { dataPanel, frame, num, series, str } from "@/test/panel-frames"
import {
  hitAt,
  renderPanel,
  preparePanelEnvironment,
} from "@/test/panel-render"

preparePanelEnvironment()

const three = [
  series({ job: "api" }, [1, 6]),
  series({ job: "web" }, [3]),
  series({ job: "db" }, [1]),
]

function pie(extra: Partial<DataPanel> = {}) {
  return dataPanel("piechart", {
    queries: [{ query: "q", legend: "{{job}}" }],
    ...extra,
  })
}

function slices() {
  return [...document.querySelectorAll("path[data-slice]")]
}

describe("pie chart panel", () => {
  it("summarises slices largest first and lists them by name", async () => {
    await renderPanel(pie(), three)
    expect(screen.getByRole("img")).toHaveAccessibleName(
      "api 6 (60.0%), web 3 (30.0%), db 1 (10.0%)"
    )
    expect(slices()).toHaveLength(3)
    const legend = screen.getByRole("group", { name: "Series" })
    expect(
      within(legend)
        .getAllByRole("button")
        .map((b) => b.getAttribute("aria-label"))
    ).toEqual(["api 6  60.0%", "db 1  10.0%", "web 3  30.0%"])
  })

  it("shows a tooltip for the hovered slice and dims the rest", async () => {
    await renderPanel(
      pie({
        display: {
          tooltip: "all",
          tooltipSort: "asc",
          tooltipHideZeros: true,
          tooltipMaxWidth: 200,
          tooltipMaxHeight: 100,
        },
      }),
      [...three, series({ job: "zero" }, [0])]
    )
    const [first] = slices()
    fireEvent.mouseEnter(first!)
    fireEvent.mouseMove(first!, { clientX: 50, clientY: 50 })
    const tooltip = screen.getByRole("tooltip")
    expect(tooltip).toHaveTextContent("db")
    expect(tooltip).not.toHaveTextContent("zero")
    fireEvent.mouseLeave(first!)
    expect(screen.queryByRole("tooltip")).toBeNull()
  })

  it("hides a slice from its legend entry", async () => {
    const { user } = await renderPanel(pie(), three)
    await user.click(screen.getByRole("button", { name: /^api/ }))
    expect(slices()).toHaveLength(2)
  })

  it.each<[string, Record<string, unknown>, Record<string, string>]>([
    [
      "a donut sorted ascending",
      { pieType: "donut", sort: "asc", sliceLabels: ["name", "percent"] },
      { pieType: "donut" },
    ],
    [
      "slice values, unsorted, legend below",
      {
        sort: "none",
        sliceLabels: ["value"],
        legend: "bottom",
        legendShow: ["value"],
      },
      { legend: "bottom" },
    ],
    [
      "no legend and no tooltip",
      { legend: "hidden", tooltip: "hidden" },
      { legend: "hidden", tooltip: "hidden" },
    ],
    [
      "a legend table sorted by value",
      {
        legendMode: "table",
        legendSortBy: "value",
        legendSortDesc: true,
        legendShow: ["value", "percent"],
        legendWidth: 200,
      },
      { legendMode: "table" },
    ],
    [
      "a legend sorted by name",
      { legendSortBy: "name", titleSize: 10, valueSize: 10 },
      {},
    ],
  ])(
    "draws %s",
    async (_name, display, data) => {
      const { view } = await renderPanel(pie({ display }), three)
      const root = view.container.querySelector<HTMLElement>("[data-slices]")
      for (const [key, value] of Object.entries(data))
        expect(root?.dataset[key]).toBe(value)
    },
    20_000
  )

  it("reduces every row of a table into slices", async () => {
    await renderPanel(
      pie({ display: { allValues: true, reduce: "sum" }, unit: "bytes" }),
      [frame([str("host", ["a", "b"]), num("used", [1024, 3072])])]
    )
    expect(slices()).toHaveLength(2)
  })

  it("explains when there is nothing to draw", async () => {
    await renderPanel(pie(), [series({ job: "api" }, [0])])
    expect(screen.getByRole("img")).toBeInTheDocument()
  })

  it("publishes slice anchors", async () => {
    const { store } = await renderPanel(
      pie({ display: { legend: "hidden" } }),
      three
    )
    expect(
      await hitAt("piechart", store, { x: 300, y: 150 })
    ).not.toBeUndefined()
  })
})
