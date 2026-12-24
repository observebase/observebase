import { screen, within } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { dataPanel, frame, num, time, times } from "@/test/panel-frames"
import {
  drawn,
  renderPanel,
  preparePanelEnvironment,
  hoverPlot,
} from "@/test/panel-render"

import {
  bodyWidth,
  candleOptions,
  directions,
  minSpacing,
  noCandlesReason,
  noVolumeReason,
  rowColors,
  volumeHeight,
} from "./candles"

preparePanelEnvironment()

const prices = frame([
  time(times(4)),
  num("open", [10, 12, 11, 11]),
  num("high", [13, 14, 12, 12]),
  num("low", [9, 11, 10, 10]),
  num("close", [12, 11, 11, 13]),
  num("volume", [100, 0, 50, null]),
  num("trades", [5, 6, 7, 8]),
])

function candles(display: Record<string, unknown> = {}) {
  return dataPanel("candlestick", {
    datasource: "pg",
    display,
  })
}

function chart() {
  return screen.getByRole("img", { name: /^Panel/ })
}

function rects() {
  return drawn.filter((call) => call.name === "fillRect").length
}

describe("candlestick panel", () => {
  it("draws candles and volume with an up and down legend", async () => {
    await renderPanel(candles(), [prices])
    expect(chart()).toBeInTheDocument()
    const legend = screen.getByRole("list", { name: "Legend" })
    expect(
      within(legend)
        .getAllByRole("listitem")
        .map((item) => item.textContent)
    ).toEqual(["Up", "Down"])
    expect(rects()).toBeGreaterThan(0)
  })

  it.each([
    [
      "ohlc bars with a flat color",
      {
        candleStyle: "ohlcbars",
        flatColor: "info",
        colorStrategy: "close-close",
      },
      ["Up", "Down", "Flat"],
    ],
    [
      "volume only on the right",
      { mode: "volume", legend: "right" },
      ["Up", "Down"],
    ],
    [
      "candles only",
      { mode: "candles", upColor: "#00ff00", downColor: "#ff0000" },
      ["Up", "Down"],
    ],
  ])("draws %s", async (_name, display, labels) => {
    await renderPanel(candles(display), [prices])
    expect(
      within(screen.getByRole("list", { name: "Legend" }))
        .getAllByRole("listitem")
        .map((item) => item.textContent)
    ).toEqual(labels)
    expect(rects()).toBeGreaterThan(0)
  })

  it("lists every series in a legend table when legend values are asked for", async () => {
    await renderPanel(
      candles({
        legendMode: "table",
        legendValues: ["max"],
        includeAllFields: true,
      }),
      [prices]
    )
    expect(screen.queryByRole("list", { name: "Legend" })).toBeNull()
    expect(await screen.findByText("trades")).toBeInTheDocument()
  }, 20_000)

  it("hides the legend", async () => {
    await renderPanel(candles({ legend: "hidden", tooltip: "hidden" }), [
      prices,
    ])
    expect(screen.queryByRole("list", { name: "Legend" })).toBeNull()
  })

  it("shows every price in the tooltip", async () => {
    const { view } = await renderPanel(candles(), [prices])
    hoverPlot(view.container, 300)
    const rows = [...view.container.querySelectorAll(".ts-tooltip-row")].map(
      (row) => row.textContent
    )
    expect(rows.toSorted()).toEqual(["Close13", "High12", "Low10", "Open11"])
  })

  it.each([
    [
      "candles",
      {},
      [frame([time(times(2)), num("open", [1, 2])])],
      noCandlesReason,
    ],
    [
      "volume",
      { mode: "volume" },
      [frame([time(times(2)), num("open", [1, 2])])],
      noVolumeReason,
    ],
  ])(
    "explains which fields %s need",
    async (_name, display, frames, reason) => {
      await renderPanel(candles(display), frames)
      expect(screen.getByText(reason)).toBeInTheDocument()
    }
  )

  it("reads renamed fields", async () => {
    const renamed = frame([
      time(times(2)),
      num("o", [1, 2]),
      num("h", [3, 4]),
      num("l", [0, 1]),
      num("c", [2, 1]),
    ])
    await renderPanel(candles({ open: "o", high: "h", low: "l", close: "c" }), [
      renamed,
    ])
    expect(chart()).toBeInTheDocument()
  })

  it("falls back to a table when there are no rows", async () => {
    await renderPanel(candles({ mode: "candles" }), [
      frame([
        time([]),
        num("open", []),
        num("high", []),
        num("low", []),
        num("close", []),
      ]),
    ])
    expect(screen.queryByRole("img", { name: /^Panel/ })).toBeNull()
  }, 20_000)
})

describe("candle helpers", () => {
  it("reads options with defaults", () => {
    expect(candleOptions({ close: "c", volume: "" })).toEqual(
      expect.objectContaining({
        mode: "candles+volume",
        candleStyle: "candles",
        colorStrategy: "open-close",
        upColor: "ok",
        downColor: "critical",
        names: { close: "c" },
      })
    )
  })

  it.each([
    ["open-close", ["up", "down", "flat", null]],
    ["close-close", ["up", "up", "down", null]],
  ] as const)("finds directions by %s", (strategy, expected) => {
    expect(directions([1, 5, 3, 1], [2, 4, 3, null], strategy)).toEqual(
      expected
    )
  })

  it("colors rows by direction and treats a missing direction as up", () => {
    const colors = rowColors([1, null], [2, 3], 3, {
      colorStrategy: "open-close",
      upColor: "#0f0",
      downColor: "#f00",
    })
    expect(colors).toEqual(["#0f0", "#0f0", "#0f0"])
  })

  it.each([
    [[0, 10, 15, 15], 5],
    [[3], Infinity],
  ])("finds the smallest gap in %o", (positions, gap) => {
    expect(minSpacing(positions)).toBe(gap)
  })

  it("sizes bodies and volume bars", () => {
    expect(bodyWidth(10, 1)).toBe(7)
    expect(bodyWidth(1000, 2)).toBe(128)
    expect(bodyWidth(0, 1)).toBe(1)
    expect(volumeHeight(50, 100, 200)).toBe(20)
    expect(volumeHeight(null, 100, 200)).toBe(0)
    expect(volumeHeight(5, 0, 200)).toBe(0)
  })
})
