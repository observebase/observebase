import { fireEvent, screen, within } from "@testing-library/react"
import { describe, expect, it, vi } from "vitest"

import type { WireFrame } from "@/dashboards/queries"
import type { DataPanel } from "@/spec"
import {
  dataPanel,
  frame,
  num,
  series,
  str,
  t0,
  time,
  times,
} from "@/test/panel-frames"
import {
  anchorsOf,
  drawn,
  hitAt,
  renderPanel,
  textsDrawn,
  preparePanelEnvironment,
  hoverPlot,
} from "@/test/panel-render"

import { must } from "../must"

preparePanelEnvironment()

const two = [
  series({ job: "api" }, [1, 2, 3, 4]),
  series({ job: "web" }, [4, 3, 2, 1]),
]

function panel(extra: Partial<DataPanel> = {}) {
  return dataPanel("timeseries", extra)
}

function chart() {
  return screen.getByRole("img", { name: /^Panel/ })
}

function tooltipRows(container: HTMLElement) {
  return [...container.querySelectorAll(".ts-tooltip-row")].map(
    (row) => row.textContent
  )
}

describe("timeseries panel", () => {
  it("draws one series per frame with a legend and an accessible summary", async () => {
    await renderPanel(panel(), two)
    expect(chart()).toHaveAccessibleName(
      "Panel: 2 series, 2026-11-21 10:00:00 to 2026-11-21 11:00:00"
    )
    expect(chart()).toHaveAttribute("data-axes", "left")
    const legend = screen.getByRole("group", { name: "Series" })
    expect(
      within(legend)
        .getAllByRole("button")
        .map((b) => b.textContent)
    ).toEqual(["api", "web"])
    expect(textsDrawn()).toEqual(expect.arrayContaining(["10:10", "4.0"]))
  })

  it("spaces dated times so that their labels do not touch", async () => {
    const hour = 3_600_000
    await renderPanel(
      panel(),
      [
        frame([
          time(times(37, hour)),
          num(
            "Value",
            times(37).map(() => 1)
          ),
        ]),
      ],
      { meta: { to: "2026-11-22T22:00:00Z" } }
    )
    const starts = drawn
      .filter(
        ({ name, args }) =>
          name === "fillText" && /^\d\d-\d\d \d/.test(String(args[0]))
      )
      .map(({ args }) => Number(args[1]))
      .toSorted((a, b) => a - b)
    const gaps = starts.slice(1).map((x, at) => x - must(starts[at]))
    expect(gaps.length).toBeGreaterThan(1)
    expect(Math.min(...gaps.filter((gap) => gap > 0))).toBeGreaterThan(77)
  })

  it("draws times in the panel's zone", async () => {
    await renderPanel(panel(), two, { timezone: "Asia/Kolkata" })
    expect(chart()).toHaveAccessibleName(/2026-11-21 15:30:00 to/)
  })

  it("shows every series at the hovered time, sorted and in the unit", async () => {
    const { view } = await renderPanel(
      panel({
        display: { tooltip: "all", tooltipSort: "asc" },
        unit: "percent",
      }),
      two
    )
    hoverPlot(view.container, 300)
    expect(view.container.querySelector(".ts-tooltip-time")).toHaveTextContent(
      "2026-11-21 10:03:00"
    )
    expect(tooltipRows(view.container)).toEqual(["web1%", "api4%"])
  })

  it("shows only the nearest series in single mode and nothing when hidden", async () => {
    const single = await renderPanel(panel(), two)
    hoverPlot(single.view.container, 300, 280)
    expect(tooltipRows(single.view.container)).toHaveLength(1)
    single.view.unmount()
    const hidden = await renderPanel(
      panel({ display: { tooltip: "hidden" } }),
      two
    )
    hoverPlot(hidden.view.container, 300)
    expect(hidden.view.container.querySelector(".ts-tooltip")).toBeNull()
  })

  it("hides zeros and adds up stacked values in the tooltip", async () => {
    const { view } = await renderPanel(
      panel({
        stack: "normal",
        display: {
          tooltip: "all",
          tooltipHideZeros: true,
          tooltipCumulative: true,
          tooltipMaxWidth: 200,
          tooltipMaxHeight: 100,
        },
      }),
      [
        series({ job: "a" }, [1, 1]),
        series({ job: "b" }, [2, 0]),
        series({ job: "c" }, [3, 3]),
      ]
    )
    expect(chart()).toHaveAttribute("data-stack", "normal")
    hoverPlot(view.container, 300)
    expect(tooltipRows(view.container)).toEqual(["c4", "a1"])
  })

  it("hides a series when its legend entry is clicked", async () => {
    const { user, store } = await renderPanel(panel(), two)
    const api = screen.getByRole("button", { name: "api" })
    await user.click(api)
    expect(api).toHaveAttribute("aria-pressed", "false")
    const anchors = await anchorsOf("timeseries")
    expect(
      anchors.hides(store.current()?.layout as never, {
        kind: "series",
        pos: { x: 0, y: 0 },
        series: { job: "api" },
      })
    ).toBe(true)
    await user.click(api)
    expect(api).toHaveAttribute("aria-pressed", "true")
  })

  it("lists legend values in a sortable table on the right", async () => {
    await renderPanel(
      panel({
        display: {
          legendMode: "table",
          legendValues: ["max", "mean"],
          legend: "right",
          legendSortBy: "max",
          legendSortDesc: true,
        },
      }),
      [
        series({ job: "api" }, [1, 2, 3, 4]),
        series({ job: "web" }, [9, 3, 2, 1]),
      ]
    )
    await screen.findByText("web", {}, { timeout: 5000 })
    expect(screen.getAllByRole("row").map((r) => r.textContent)).toEqual([
      "SeriesMaxMean",
      "web93.75",
      "api42.50",
    ])
  }, 20_000)

  it("leaves series out of the legend when asked", async () => {
    await renderPanel(
      panel({
        display: {
          legendMode: "list",
          legendValues: ["last"],
          legendHideZero: true,
          legendHideEmpty: true,
        },
        overrides: [{ match: { seriesRegex: "/web/" }, hideInLegend: true }],
      }),
      [
        ...two,
        series({ job: "zero" }, [0, 0, 0, 0]),
        series({ job: "empty" }, [null, null, null, null]),
      ]
    )
    const legend = screen.getByRole("group", { name: "Series" })
    expect(
      within(legend)
        .getAllByRole("button")
        .map((b) => b.getAttribute("aria-label"))
    ).toEqual(["api Last 4"])
  })

  it("draws no legend when it is hidden", async () => {
    await renderPanel(
      panel({ display: { legend: "hidden", xAxis: "hidden" } }),
      two
    )
    expect(screen.queryByRole("group", { name: "Series" })).toBeNull()
  })

  it.each<[string, Partial<DataPanel>, Record<string, string>]>([
    ["bars", { style: "bars", barAlignment: "before", fill: 80 }, {}],
    ["points", { style: "points", pointShape: "square" }, {}],
    [
      "smooth filled lines",
      { lineInterpolation: "smooth", fill: 30, points: "always" },
      {},
    ],
    [
      "steps",
      {
        lineInterpolation: "stepAfter",
        lineStyle: "dashed",
        spanNulls: 120_000,
      },
      {},
    ],
    [
      "percent stacks",
      { stack: "percent", unit: "bytes" },
      { "data-stack": "percent" },
    ],
    [
      "a right log axis",
      {
        axis: "right",
        scale: "log",
        logBase: 2,
        axisLabel: "Load",
        axisBorder: true,
        axisGrid: false,
      },
      { "data-axes": "right" },
    ],
    [
      "a symlog axis centred on zero",
      {
        scale: "symlog",
        linearThreshold: 1,
        axisCenteredZero: true,
        axisSoftMin: -5,
        axisSoftMax: 5,
        min: -10,
        max: 10,
      },
      {},
    ],
    [
      "series colours",
      {
        colorMode: "fixed",
        color: "#ff0000",
        axisColor: "series",
        axisWidth: 40,
        decimals: 1,
      },
      {},
    ],
    ["values on points", { showValues: true, points: "always" }, {}],
    [
      "negative values below the axis",
      {
        overrides: [
          { match: { seriesRegex: "/web/" }, valueTransform: "negativeY" },
        ],
      },
      {},
    ],
    [
      "constant series",
      {
        overrides: [
          { match: { seriesRegex: "/web/" }, valueTransform: "constant" },
        ],
      },
      {},
    ],
    [
      "fills between series",
      {
        overrides: [
          { match: { seriesRegex: "/api/" }, fillBelowTo: "web", fill: 20 },
        ],
      },
      {},
    ],
    ["inserted gaps", { insertNulls: 30_000, nullAsZero: false }, {}],
    ["nulls as zero", { nullAsZero: true }, {}],
    ["a hidden axis", { axis: "hidden" }, { "data-axes": "hidden" }],
    [
      "stack groups",
      {
        stack: "normal",
        overrides: [{ match: { seriesRegex: "/web/" }, stackGroup: "b" }],
      },
      { "data-stack": "normal" },
    ],
    [
      "gradient colour schemes",
      { colorMode: "scheme", colorScheme: "viridis", colorBy: "max" },
      {},
    ],
    ["shades", { colorMode: "shades", color: "blue" }, {}],
    [
      "palette by name",
      {
        colorMode: "paletteByName",
        lineColor: "#00ff00",
        fillColor: "#0000ff",
        pointColor: "#ff00ff",
        lineDash: [4, 2],
        lineStyle: "dotted",
      },
      {},
    ],
  ])("draws %s", async (_name, extra, attributes) => {
    await renderPanel(panel(extra), [
      series({ job: "api" }, [1, null, 3, 4, 5, null, 7]),
      series({ job: "web" }, [4, 3, -2, 1, 0, 2, 3]),
    ])
    for (const [name, value] of Object.entries(attributes)) {
      expect(chart()).toHaveAttribute(name, value)
    }
    expect(drawn.length).toBeGreaterThan(0)
  })

  it.each([
    "line",
    "dashed",
    "area",
    "line+area",
    "dashed+area",
    "series",
  ] as const)("draws %s thresholds", async (thresholdsStyle) => {
    const { view } = await renderPanel(
      panel({
        thresholdsStyle,
        thresholds: [{ color: "green" }, { value: 2.5, color: "red" }],
        display: { tooltip: "all" },
      }),
      two
    )
    hoverPlot(view.container, 300)
    expect(tooltipRows(view.container)).toHaveLength(2)
  })

  it("draws percentage thresholds against the field range", async () => {
    await renderPanel(
      panel({
        thresholdsStyle: "line",
        thresholdMode: "percentage",
        thresholds: [{ color: "green" }, { value: 50, color: "#ff0000" }],
      }),
      two
    )
    expect(chart()).toBeInTheDocument()
  })

  it("names an axis label in the summary", async () => {
    await renderPanel(
      panel({
        overrides: [
          {
            match: { seriesRegex: "/web/" },
            axis: "right",
            axisLabel: "Errors",
          },
        ],
      }),
      two
    )
    expect(chart()).toHaveAttribute("data-axes", "left right")
    expect(chart()).toHaveAccessibleName(/axes: Errors$/)
  })

  it("draws a time-shifted comparison as ghost series", async () => {
    await renderPanel(panel(), two, {
      ghost: [series({ job: "api" }, [2, 2, 2, 2])],
    })
    expect(chart()).toHaveAttribute("data-ghosts", "1")
  })

  it("draws exemplars and names them in the summary", async () => {
    const exemplars: WireFrame[] = [
      frame(
        [
          time([t0 + 60_000, t0 + 120_000]),
          num("Value", [2, 3]),
          str("trace_id", ["abc", "def"]),
        ],
        { labels: { job: "api" } }
      ),
    ]
    const { view } = await renderPanel(
      panel({ queries: [{ query: "q", exemplar: true }] }),
      two,
      {
        exemplars,
        meta: {
          queries: [
            {
              ref: "A",
              kind: "range",
              step_ms: 60_000,
              exemplars: "truncated",
            },
          ],
        },
      }
    )
    expect(chart()).toHaveAccessibleName(/2 series, 2 exemplars/)
    expect(
      screen.getByText("Showing the newest 2,000 exemplars.")
    ).toBeInTheDocument()
    hoverPlot(view.container, 300)
  })

  it("selects a time range by dragging", async () => {
    const onTimeRangeSelect = vi.fn<(from: number, to: number) => void>()
    const { view } = await renderPanel(panel(), two, { onTimeRangeSelect })
    const over = hoverPlot(view.container, 100)
    fireEvent.mouseDown(over, { clientX: 100, clientY: 100, button: 0 })
    fireEvent.mouseMove(over, { clientX: 400, clientY: 100, movementX: 300 })
    fireEvent.mouseUp(document, { clientX: 400, clientY: 100, button: 0 })
    expect(onTimeRangeSelect).toHaveBeenCalledTimes(1)
    const [from, to] = must(onTimeRangeSelect.mock.calls[0])
    expect(from).toBeLessThan(to)
  })

  it("follows a peer panel's cursor", async () => {
    const { view, cursor } = await renderPanel(
      panel({ display: { tooltip: "all" } }),
      two
    )
    cursor.setMode("tooltip")
    const peer = cursor.join(() => undefined)
    peer.move(t0 + 2 * 60_000)
    expect(tooltipRows(view.container)).toHaveLength(2)
    peer.move(null)
    expect(view.container.querySelector(".ts-tooltip")).not.toBeVisible()
    peer.leave()
  })

  it("publishes anchors for times and series", async () => {
    const { store } = await renderPanel(panel(), two)
    expect(await hitAt("timeseries", store, { x: 300, y: 100 })).toEqual(
      expect.objectContaining({
        kind: "time",
        from: "2026-11-21T10:03:00.000Z",
      })
    )
    const anchors = await anchorsOf("timeseries")
    const layout = store.current()?.layout as never
    expect(
      anchors.locate(layout, {
        kind: "time",
        pos: { x: 0.5, y: 0.5 },
        from: "2026-11-21T10:02:00.000Z",
      } as never)?.width
    ).toBeTypeOf("number")
    expect(
      anchors.rangeTest(layout, { x: 50, y: 50 }, { x: 400, y: 50 })
    ).toEqual(expect.objectContaining({ kind: "range" }))
  })

  it("falls back to a table when there is no time series", async () => {
    await renderPanel(panel(), [frame([str("host", ["a"]), num("cpu", [1])])])
    await screen.findByText("host", {}, { timeout: 5000 })
    expect(screen.queryByRole("img", { name: /^Panel/ })).toBeNull()
  }, 20_000)

  it("draws a trend panel against a number x field", async () => {
    await renderPanel(dataPanel("trend", { display: { xField: "x" } }), [
      frame([num("x", [1, 2, 3]), num("y", [3, 1, 2])]),
    ])
    expect(
      screen.getByRole("img", { name: "Panel: 1 series" })
    ).toBeInTheDocument()
  })

  it("explains a trend panel without an x field", async () => {
    await renderPanel(dataPanel("trend"), [frame([str("x", ["a"])])])
    expect(
      screen.getByText("A trend needs a numeric field for its x axis.")
    ).toBeInTheDocument()
  })

  it("draws long ranges with day ticks", async () => {
    await renderPanel(
      panel(),
      [
        series(
          {},
          Array.from({ length: 50 }, (_, i) => i)
        ),
      ],
      {
        meta: { from: "2026-11-01T00:00:00Z", to: "2026-11-21T00:00:00Z" },
      }
    )
    expect(textsDrawn().some((text) => /11-\d\d|Nov/.test(text))).toBe(true)
  })

  it("keeps hourly data in order across a wide range", async () => {
    const xs = times(24, 3_600_000)
    await renderPanel(
      panel(),
      [
        frame([
          time(xs),
          num(
            "v",
            xs.map((_, i) => i % 5)
          ),
        ]),
      ],
      {
        meta: { from: "2026-11-21T10:00:00Z", to: "2026-11-22T10:00:00Z" },
      }
    )
    expect(chart()).toHaveAttribute("data-series", "1")
  })
})
