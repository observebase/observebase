import { fireEvent, screen, within } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import type { WireFrame } from "@/dashboards/queries"
import { dataPanel, frame, num, str } from "@/test/panel-frames"
import {
  drawn,
  renderPanel,
  preparePanelEnvironment,
} from "@/test/panel-render"

import { createFieldResolver } from "../field-config"
import { prepareFrames } from "../transforms"
import {
  axisFraction,
  axisTicks,
  missingFieldsReason,
  nearestPoint,
  pointsAtX,
  tooltipHits,
  xyData,
  xyModel,
  xyOptions,
} from "./xy-model"

preparePanelEnvironment()

const steps = Array.from({ length: 11 }, (_, i) => i)

function load(extra: Partial<Omit<WireFrame, "fields">> = {}): WireFrame {
  return frame(
    [
      num("load", steps),
      num(
        "latency",
        steps.map((i) => i * 10)
      ),
      num(
        "errors",
        steps.map((i) => (i % 2 === 0 ? 0 : i))
      ),
      num(
        "requests",
        steps.map((i) => 100 + i)
      ),
      str(
        "host",
        steps.map(() => "a")
      ),
    ],
    extra
  )
}

function xy(
  display: Record<string, unknown> = {},
  props: Record<string, unknown> = {}
) {
  return dataPanel("xychart", {
    datasource: "pg",
    display,
    ...props,
  })
}

function chart() {
  return screen.getByRole("img", { name: /^XY chart with/ })
}

function hoverCenter() {
  const canvas = chart()
  const width = Number(
    canvas.getAttribute("width") ?? canvas.style.width.replace("px", "")
  )
  fireEvent.pointerMove(canvas, { clientX: width / 2, clientY: 134 })
}

function modelOf(
  display: Record<string, unknown>,
  props: Record<string, unknown> = {},
  frames = [load({ name: "hosts" })]
) {
  const panel = xy(display, props)
  return xyModel(
    xyData(prepareFrames(panel, frames), createFieldResolver(panel), display)
  )
}

describe("xychart panel", () => {
  it("plots every other number field against the x field", async () => {
    await renderPanel(xy({ xField: "load" }), [load()])
    expect(chart()).toHaveAccessibleName("XY chart with 3 series")
    expect(screen.getByRole("button", { name: /latency/ })).toBeInTheDocument()
    expect(drawn.some((call) => call.name === "arc")).toBe(true)
  })

  it("explains what an XY chart needs when there is one number field", async () => {
    await renderPanel(xy(), [
      frame([
        num("load", steps),
        str(
          "host",
          steps.map(() => "a")
        ),
      ]),
    ])
    expect(screen.getByText(missingFieldsReason)).toBeInTheDocument()
  })

  it.each([
    ["single", ["latency"]],
    ["all", ["latency", "errors", "requests"]],
  ])("shows a %s tooltip near a point", async (tooltip, names) => {
    await renderPanel(xy({ xField: "load", tooltip }), [load()])
    hoverCenter()
    const tip = await screen.findByRole("tooltip")
    expect(tip).toHaveTextContent("load5")
    for (const name of names) expect(tip).toHaveTextContent(name)
    fireEvent.pointerLeave(chart())
    expect(screen.queryByRole("tooltip")).toBeNull()
  })

  it("names mapped series and shows size and color in the tooltip", async () => {
    await renderPanel(
      xy(
        {
          series: [
            {
              x: "load",
              y: "latency",
              size: "requests",
              color: "errors",
              name: "Hosts",
            },
          ],
          pointSizeMin: 20,
          pointSizeMax: 4,
        },
        { colorMode: "scheme" }
      ),
      [load()]
    )
    expect(chart()).toHaveAccessibleName("XY chart with 1 series")
    hoverCenter()
    const tip = await screen.findByRole("tooltip")
    expect(within(tip).getByText("Hosts")).toBeInTheDocument()
    expect(tip).toHaveTextContent("requests105")
    expect(tip).toHaveTextContent("errors5")
  })

  it("hides a series when its legend entry is clicked", async () => {
    const { user } = await renderPanel(xy({ xField: "load" }), [load()])
    await user.click(screen.getByRole("button", { name: /errors/ }))
    expect(chart()).toHaveAccessibleName("XY chart with 2 series")
  })

  it.each([
    ["lines", { show: "lines" }, { lineStyle: "dashed", lineWidth: 2 }],
    [
      "points and lines",
      { show: "points+lines" },
      { pointShape: "square", pointStrokeWidth: 1, fill: 50 },
    ],
  ])("draws %s", async (_name, display, props) => {
    const { view } = await renderPanel(
      xy({ xField: "load", ...display }, props),
      [load()]
    )
    expect(view.container.querySelector("[data-show]")).toHaveAttribute(
      "data-show",
      display.show
    )
    expect(drawn.some((call) => call.name === "lineTo")).toBe(true)
  })

  it("labels both axes and puts the y axis at the end", async () => {
    const { view } = await renderPanel(
      xy(
        { xField: "load", legend: "right" },
        {
          axisLabel: "Latency",
          axis: "right",
          axisColor: "series",
          overrides: [
            { match: { field: "load" }, axisLabel: "Load", unit: "percent" },
          ],
        }
      ),
      [load()]
    )
    const labels = [
      ...view.container.querySelectorAll('[data-part="axis-label"]'),
    ].map((label) => label.textContent)
    expect(labels).toEqual(["Latency", "Load"])
    expect(view.container.querySelector("[data-legend]")).toHaveAttribute(
      "data-legend",
      "right"
    )
  })

  it("hides both axes and the legend", async () => {
    const { view } = await renderPanel(
      xy({ xField: "load", legend: "hidden" }, { axis: "hidden" }),
      [load()]
    )
    expect(view.container.querySelector("[data-legend]")).toHaveAttribute(
      "data-legend",
      "hidden"
    )
    expect(
      view.container.querySelectorAll('[aria-hidden="true"] span')
    ).toHaveLength(0)
  })

  it("drops points a log scale cannot draw", () => {
    const model = modelOf(
      { series: [{ x: "load", y: "errors" }] },
      { scale: "log" }
    )
    expect(model.series[0]?.points.map((point) => point[1])).toEqual([
      1, 3, 5, 7, 9,
    ])
    expect(model.y.range).toEqual({ min: 1, max: 10 })
  })
})

describe("xy model", () => {
  it("reads options with defaults", () => {
    expect(
      xyOptions({
        pointSizeMin: 9,
        pointSizeMax: 3,
        legendSortBy: "max",
        legendWidth: 120,
        legendMode: "table",
      })
    ).toEqual(
      expect.objectContaining({
        show: "points",
        pointSize: 5,
        pointSizeMin: 3,
        pointSizeMax: 9,
        legend: "bottom",
        legendMode: "table",
        legendSortBy: "max",
        legendWidth: 120,
        tooltip: "single",
        tooltipSort: "none",
      })
    )
  })

  it.each([
    [
      "by frame name",
      [{ frame: "hosts", x: "load", y: "latency" }],
      ["latency"],
    ],
    [
      "by frame pattern",
      [{ frame: "/^ho/", x: "load", y: "/^(latency|errors)$/" }],
      ["latency", "errors"],
    ],
    ["by a bad pattern", [{ frame: "/(/", x: "load" }], []],
    ["by query", [{ query: "B", x: "load" }], []],
  ])("maps series %s", (_name, series, names) => {
    expect(
      modelOf({ series }, {}, [load({ name: "hosts" })]).series.map((item) =>
        item.name === "hosts" ? item.yName : item.name
      )
    ).toEqual(names)
  })

  it("prefixes a mapping's name to each of its several series", () => {
    const model = modelOf(
      { series: [{ x: "load", y: "/s$/", name: "Host" }] },
      {},
      [load()]
    )
    expect(model.series.map((item) => item.name)).toEqual([
      "Host errors",
      "Host requests",
    ])
  })

  it("finds the nearest point and the points at an x", () => {
    const model = modelOf({ xField: "load" })
    const scale = { width: 110, height: 110, radius: 10 }
    const x = axisFraction(model.x, 5) * 110
    const y = (1 - axisFraction(model.y, 50)) * 110
    expect(nearestPoint(model, x + 3, y - 3, scale)).toEqual(
      expect.objectContaining({ index: 5 })
    )
    expect(nearestPoint(model, 0, 0, scale)).toBeNull()
    expect(nearestPoint(model, 0, 0, { ...scale, width: 0 })).toBeNull()
    expect(pointsAtX(model, 4.6).map((point) => point.index)).toEqual([5, 5, 5])
  })

  it("sorts tooltip rows and hides zeros", () => {
    const model = modelOf({ xField: "load" })
    const at = (x: number) => pointsAtX(model, x)
    expect(
      tooltipHits(model, at(4), {
        tooltipSort: "desc",
        tooltipHideZeros: true,
      }).map((hit) => model.series[hit.series]?.yName)
    ).toEqual(["requests", "latency"])
  })

  it.each([
    [{ min: 0, max: 100 }, 4, ["0", "50", "100"]],
    [{ min: 0, max: 0 }, 4, []],
    [{ min: 1, max: 1000 }, 3, ["1", "100"]],
  ])("ticks %o", (range, count, texts) => {
    const scale =
      range.min === 1
        ? { kind: "log" as const, logBase: 10 as const, linearThreshold: 1 }
        : undefined
    expect(
      axisTicks(range, undefined, count, scale).map((tick) => tick.text)
    ).toEqual(texts)
  })
})
