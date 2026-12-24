import { describe, expect, it } from "vitest"

import { dataPanel, frame, num } from "@/test/panel-frames"

import { createFieldResolver } from "../field-config"
import { must } from "../must"
import { prepareFrames } from "../transforms"
import {
  arcPath,
  gaugeLimits,
  gaugeModel,
  gaugeSizes,
  valueFontSize,
} from "./gauge-model"

function gauges(
  values: (number | null)[],
  props: Record<string, unknown> = {},
  display: Record<string, unknown> = {}
) {
  const panel = dataPanel("gauge", { ...props, display })
  return gaugeModel(
    prepareFrames(panel, [frame([num("v", values)])]),
    createFieldResolver(panel),
    display,
    "UTC"
  )
}

function only(
  values: (number | null)[],
  props: Record<string, unknown> = {},
  display: Record<string, unknown> = {}
) {
  return must(gauges(values, props, display)[0])
}

describe("gauge geometry", () => {
  it("draws no arc when it would run backwards", () => {
    expect(arcPath(0.5, 0.5, 40)).toBe("")
    expect(arcPath(0.9, 0.1, 40)).toBe("")
    expect(arcPath(0, 1, 40)).toContain(" 1 1 ")
  })

  it("shrinks the value to leave room for the more links mark", () => {
    expect(valueFontSize("100", true)).toBeLessThan(valueFontSize("100"))
  })

  it("reads only positive sizes and limits", () => {
    expect(gaugeLimits({ minWidth: 120, minHeight: -1 })).toEqual({
      minWidth: 120,
      minHeight: undefined,
    })
    expect(gaugeSizes({ titleSize: "12", valueSize: 30 })).toEqual({
      titleSize: undefined,
      valueSize: 30,
    })
  })
})

describe("gauge model", () => {
  it("compacts a long number to six characters", () => {
    const gauge = only([1234567])
    expect(gauge.text).toBe("1,234,567")
    expect(gauge.compact.length).toBeLessThanOrEqual(6)
  })

  it("compacts a long value with a unit to its shortest form", () => {
    const gauge = only([123456789], { unit: "bytes", decimals: 5 })
    expect(gauge.compact.length).toBeLessThan(gauge.text.length)
  })

  it("never compacts a small value to read as zero", () => {
    const gauge = only([0.000123456], { decimals: 9 })
    expect(gauge.compact).toMatch(/[1-9]/)
  })

  it("keeps a mapped or missing value's text whole", () => {
    expect(
      only([5], {
        mappings: [{ value: "5", text: "Degraded mode" }],
      }).compact
    ).toBe("Degraded mode")
    const empty = only([null], { noValue: "Nothing here" })
    expect(empty.compact).toBe("Nothing here")
    expect(empty.arc).toEqual({ from: 0, to: 0 })
    expect(empty.meterValue).toBe(empty.min)
  })

  it("starts the arc at the neutral value", () => {
    const gauge = only([20], { min: 0, max: 100, neutral: 50 })
    expect(gauge.arc).toEqual({ from: 0.2, to: 0.5 })
  })

  it("shows no threshold word when a mapped color draws the value", () => {
    const gauge = only([90], {
      mappings: [{ value: "90", text: "High", color: "info" }],
      thresholds: [{ color: "ok" }, { value: 50, color: "critical" }],
    })
    expect(gauge.threshold.color).toBeNull()
  })

  it("marks and labels percentage thresholds inside the range", () => {
    const gauge = only(
      [40],
      {
        min: 0,
        max: 200,
        thresholdMode: "percentage",
        thresholds: [
          { color: "ok" },
          { value: 50, color: "warning" },
          { value: 40, color: "critical" },
          { value: 150, color: "info" },
        ],
      },
      { thresholdMarkers: true, thresholdLabels: true }
    )
    expect(gauge.markers).toEqual([
      { from: 0, to: 0.5, color: "var(--threshold-ok)" },
      { from: 0.4, to: 1, color: "var(--threshold-critical)" },
    ])
    expect(gauge.labels.map(({ text }) => text)).toEqual(["100", "80"])
  })

  it("labels absolute thresholds with enough decimals and skips those outside", () => {
    const gauge = only(
      [5],
      {
        min: 0,
        max: 10,
        decimals: 1,
        thresholds: [
          { color: "ok" },
          { value: 2.25, color: "warning" },
          { value: 4, color: "critical" },
          { value: 20, color: "info" },
        ],
      },
      { thresholdLabels: true }
    )
    expect(gauge.labels.map(({ text }) => text)).toEqual(["2.25", "4.0"])
    const plain = only(
      [5],
      {
        min: 0,
        max: 10,
        thresholds: [{ color: "ok" }, { value: 2.5, color: "warning" }],
      },
      { thresholdLabels: true }
    )
    expect(plain.labels.map(({ text }) => text)).toEqual(["2.5"])
    expect(only([5], {}, { thresholdLabels: true }).labels).toEqual([])
    const custom = only(
      [5],
      {
        min: 0,
        max: 10,
        unit: "hex0x",
        thresholds: [{ color: "ok" }, { value: 10, color: "warning" }],
      },
      { thresholdLabels: true }
    )
    expect(custom.labels.map(({ text }) => text)).toEqual(["0xA"])
  })
})
