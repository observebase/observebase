import { describe, expect, it } from "vitest"

import { unitGroups, unitLabel } from "./unit-catalog"
import {
  abbreviateTimeUnits,
  axisFormat,
  commonDecimals,
  decimalsByUnit,
  formatValue,
  formatValueParts,
  ownDecimals,
  parseUnit,
} from "./units"

describe("formatValue", () => {
  it.each([
    [null, undefined, undefined, "-"],
    [undefined, "bytes", undefined, "-"],
    [Number.NaN, undefined, undefined, "NaN"],
    [Infinity, undefined, undefined, "+Inf"],
    [-Infinity, undefined, undefined, "-Inf"],
    [1234.5678, undefined, undefined, "1,234.57"],
    [0.000123, undefined, undefined, "0.00012"],
    [1.5, "none", 3, "1.500"],
    [1500, "short", undefined, "1.5 K"],
    [2_500_000, "short", undefined, "2.5 Mil"],
    [2_500_000, "sishort", undefined, "2.5 M"],
    [42, "percent", undefined, "42%"],
    [0.42, "percentunit", undefined, "42%"],
    [255, "hex0x", undefined, "0xFF"],
    [-255, "hex", undefined, "-FF"],
    [12345, "sci", undefined, "1.23e+4"],
    [12345, "sci", 1, "1.2e+4"],
    [7, "string", undefined, "7"],
    [0, "bool", undefined, "false"],
    [1, "bool_yes_no", undefined, "Yes"],
    [0, "bool_on_off", undefined, "Off"],
    [1024, "bytes", undefined, "1 KiB"],
    [1536, "kbytes", undefined, "1.5 MiB"],
    [1000, "decbytes", undefined, "1 kB"],
    [512, "bytes", undefined, "512 B"],
    [2048, "binBps", undefined, "2 KiB/s"],
    [2000, "bps", undefined, "2 kb/s"],
    [1500, "reqps", undefined, "1.5 K req/s"],
    [2_000_000, "hertz", undefined, "2 MHz"],
    [1500, "ms", undefined, "1.5 s"],
    [0, "ms", undefined, "0 ms"],
    [90, "s", undefined, "1.5 min"],
    [0.5, "s", undefined, "500 ms"],
    [-2, "h", undefined, "-2 hour"],
    [90_061_001, "dtdurationms", undefined, "1d 1h 1m"],
    [0, "dtdurations", undefined, "0s"],
    [-61, "dtdurations", undefined, "-1m 1s"],
    [3725, "dthms", undefined, "01:02:05"],
    [-3725, "clocks", undefined, "-01:02:05"],
    [90_061, "dtdhms", undefined, "1d 01:01:01"],
    [-61, "dtdhms", undefined, "-00:01:01"],
    [6000, "timeticks", undefined, "00:01:00"],
    [61_000, "clockms", undefined, "00:01:01"],
    [1500, "watt", undefined, "1.5 kW"],
    [12.5, "celsius", undefined, "12.5 °C"],
    [1234.5, "currencyUSD", undefined, "$1,234.50"],
    [1234.5, "currencyUSD", 0, "$1,235"],
    [25_000, "currencyEUR", undefined, "€25K"],
    [3, "currencyBTC", undefined, "฿3"],
    [0.002, "farad", undefined, "2 mF"],
    [2500, "mflops", undefined, "2.5 GFLOPS"],
    [45, "degree", undefined, "45°"],
    [3, "suffix: req", undefined, "3 req"],
    [3, "prefix:$ ", undefined, "$ 3"],
    [2500, "count:jobs", undefined, "2.5 K jobs"],
    [2500, "currency:£", undefined, "£2.5 K"],
    [2500, "si:mW", undefined, "2.5 W"],
    [2500, "si:\u03bcV", undefined, "2.5 mV"],
    [2500, "si:Hz", undefined, "2.5 kHz"],
    [3, "unknown-unit", undefined, "3"],
    [3, "suffix:", undefined, "3"],
  ])(
    "formats %j in unit %j with %j decimals as %j",
    (value, unit, decimals, text) => {
      expect(formatValue(value, unit, decimals)).toBe(text)
    }
  )

  it("formats a custom time unit with its tokens", () => {
    const ms = Date.UTC(2026, 0, 2, 3, 4, 5)
    const local = new Date(ms)
    expect(formatValue(ms, "time:YYYY-MM-DD")).toBe(
      `${local.getFullYear()}-0${local.getMonth() + 1}-0${local.getDate()}`
    )
  })

  it.each([
    "dateTimeAsIso",
    "dateTimeAsUS",
    "dateTimeAsLocal",
    "dateTimeFromNow",
  ])("shows a dash for a date unit %s given an impossible date", (unit) => {
    expect(formatValue(8.64e16, unit)).toBe("-")
  })

  it("shows only the time for a date today when the unit asks for it", () => {
    const now = new Date()
    now.setHours(10, 11, 12, 0)
    expect(formatValue(now.getTime(), "dateTimeAsIsoNoDateIfToday")).toBe(
      "10:11:12"
    )
    expect(formatValue(Date.UTC(2020, 0, 1), "dateTimeAsIso")).toMatch(
      /^20(19-12-31|20-01-01) \d\d:\d\d:\d\d$/
    )
    expect(formatValue(Date.UTC(2020, 0, 1), "dateTimeAsUS")).toContain("/20")
    expect(formatValue(Date.now() - 3_600_000, "dateTimeFromNow")).toBe(
      "1 hour ago"
    )
    expect(formatValue(Date.now() - 30_000, "dateTimeFromNow")).toBe(
      "30 seconds ago"
    )
    expect(formatValue(Date.now() - 86_400_000, "dateTimeFromNow")).toBe(
      "yesterday"
    )
  })

  it("splits a value into its prefix, amount and suffix", () => {
    expect(formatValueParts(1024, "bytes")).toEqual({
      prefix: "",
      amount: "1",
      suffix: " KiB",
    })
    expect(formatValueParts(5, "currency:$")).toEqual({
      prefix: "$",
      amount: "5",
      suffix: "",
    })
  })
})

describe("parseUnit", () => {
  it.each([
    [undefined, { kind: "id", id: "none" }],
    ["", { kind: "id", id: "none" }],
    ["bytes", { kind: "id", id: "bytes" }],
    ["suffix: ms ", { kind: "suffix", text: "ms" }],
    ["prefix: $", { kind: "prefix", text: " $" }],
    ["time:HH:mm", { kind: "time", text: "HH:mm" }],
    ["count:  ", { kind: "id", id: "none" }],
    ["made-up", { kind: "id", id: "none" }],
  ])("reads %j as %j", (unit, parsed) => {
    expect(parseUnit(unit)).toEqual(parsed)
  })
})

describe("abbreviateTimeUnits", () => {
  it.each([
    ["2 hour", "2 h"],
    ["1.5 day", "1.5 d"],
    ["3 week", "3 w"],
    ["1 year", "1 y"],
    ["2 min", "2 min"],
    ["hour", "hour"],
  ])("abbreviates %j to %j", (text, short) => {
    expect(abbreviateTimeUnits(text)).toBe(short)
  })
})

describe("commonDecimals", () => {
  it("keeps the decimals the caller gave", () => {
    expect(commonDecimals([1.2345], undefined, 1)).toBe(1)
  })

  it("is undefined for a unit that formats itself", () => {
    expect(commonDecimals([1], "bool")).toBeUndefined()
  })

  it("is undefined when no value is a finite number", () => {
    expect(commonDecimals([null, undefined, Number.NaN])).toBeUndefined()
  })

  it("is the widest decimals any value needs, capped at four significant figures", () => {
    expect(commonDecimals([1, 2.5, 3.25])).toBe(2)
    expect(commonDecimals([1234.5, 2.25])).toBe(0)
    expect(commonDecimals([0, 0])).toBe(0)
  })
})

describe("decimalsByUnit", () => {
  it("shares decimals among items of a unit that have none of their own", () => {
    const decimals = decimalsByUnit([
      { unit: "bytes", value: 1536 },
      { unit: "bytes", value: 1024 },
      { unit: "percent", value: 12.25 },
      { unit: "percent", decimals: 0, value: 1.123456 },
    ])
    expect(decimals.get("bytes")).toBe(1)
    expect(decimals.get("percent")).toBe(2)
  })
})

describe("ownDecimals", () => {
  it.each([
    [1, undefined, 0],
    [1.25, undefined, 2],
    [0.1 + 0.2, undefined, 1],
    [1536, "bytes", 1],
    [1 / 3, undefined, 8],
    [Infinity, undefined, undefined],
    [1, "bool", undefined],
  ])("ownDecimals(%j, %j) is %j", (value, unit, decimals) => {
    expect(ownDecimals(value, unit)).toBe(decimals)
  })
})

describe("axisFormat", () => {
  it("gives every tick of a suffix the decimals its finest tick needs", () => {
    const format = axisFormat([0, 0.5, 1, 1.5, null], undefined)
    expect([0, 0.5, 1].map(format)).toEqual(["0.0", "0.5", "1.0"])
  })

  it("keeps the decimals per suffix", () => {
    const format = axisFormat([512, 1024, 1536], "bytes")
    expect(format(512)).toBe("512 B")
    expect(format(1024)).toBe("1.0 KiB")
  })

  it("uses the caller's decimals when given", () => {
    expect(axisFormat([1, 2], undefined, 2)(1)).toBe("1.00")
  })

  it("keeps three significant digits on edges that are not round", () => {
    const edges = [0.001992541, 0.5073604122, 1.01272828, 1.51809615]
    const format = axisFormat(edges, "s")
    expect(edges.map(format)).toEqual(["2 ms", "507 ms", "1.01 s", "1.52 s"])
  })

  it("adds decimals back when fewer would print two ticks alike", () => {
    const ticks = [100.1, 100.2, 100.3]
    expect(ticks.map(axisFormat(ticks, undefined))).toEqual([
      "100.1",
      "100.2",
      "100.3",
    ])
  })
})

describe("unitLabel", () => {
  it.each([
    [undefined, "None"],
    ["none", "None"],
    ["bytes", "bytes, IEC (bytes)"],
    ["suffix:req", 'Custom suffix "req"'],
    ["prefix:$", 'Custom prefix "$"'],
    ["si:", 'Custom si ""'],
    ["weird", 'Unknown unit "weird"'],
  ])("labels %j as %j", (unit, label) => {
    expect(unitLabel(unit)).toBe(label)
  })

  it("lists every unit once, in labelled groups", () => {
    const ids = unitGroups.flatMap((group) =>
      group.units.map((unit) => unit.id)
    )
    expect(new Set(ids).size).toBe(ids.length)
    for (const id of ids) expect(formatValue(1, id)).not.toBe("")
  })
})
