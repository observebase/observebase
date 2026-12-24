import { describe, expect, it } from "vitest"

import type { PreparedFrame } from "@/panels/transforms/names"

import { framesToCsv, framesToTable, panelFileName } from "./csv"
import { dataColumnWidth, fitColumnWidths } from "./data-columns"
import { noTiming, timingReducer } from "./request-timing"
import { frameStats, queryVariables } from "./stats"

const t0 = Date.UTC(2026, 11, 1, 10, 0, 0)
const t1 = t0 + 60_000

function series(
  ref: string,
  labels: Record<string, string>,
  times: number[],
  values: unknown[]
): PreparedFrame {
  return {
    ref,
    labels,
    fields: [
      { name: "time", type: "time", values: times },
      { name: "value", type: "number", values, labels },
    ],
  } as PreparedFrame
}

describe("framesToTable", () => {
  it("has no columns for no frames", () => {
    expect(framesToTable([])).toEqual({ columns: [], rows: [] })
  })

  it("lists one frame's rows with raw values", () => {
    const frame = {
      ref: "A",
      fields: [
        { name: "time", type: "time", values: [t0, null] },
        { name: "host", type: "string", values: ["a", null] },
        { name: "up", type: "bool", values: [true, false] },
        { name: "n", type: "number", values: [Infinity, -Infinity] },
        { name: "doc", type: "other", values: [{ k: 1 }, undefined] },
      ],
    } as PreparedFrame
    expect(framesToTable([frame])).toEqual({
      columns: ["time", "host", "up", "n", "doc"],
      rows: [
        ["2026-12-01T10:00:00.000Z", "a", "true", "+Inf", '{"k":1}'],
        ["", "", "false", "-Inf", ""],
      ],
    })
  })

  it("joins series that share unique times into one row per time", () => {
    const table = framesToTable([
      series("A", { job: "api" }, [t1, t0], [2, 1]),
      series("B", { job: "web" }, [t0], [5]),
    ])
    expect(table.columns).toHaveLength(3)
    expect(table.columns[0]).toBe("time")
    expect(table.rows).toEqual([
      ["2026-12-01T10:00:00.000Z", "1", "5"],
      ["2026-12-01T10:01:00.000Z", "2", ""],
    ])
  })

  it("stacks frames that cannot join, labelled by series", () => {
    const logs = {
      ref: "L",
      name: "logs",
      fields: [{ name: "line", type: "string", values: ["x", "y"] }],
    } as PreparedFrame
    const repeated = series("A", { job: "api" }, [t0, t0], [1, 2])
    const table = framesToTable([logs, repeated])
    expect(table.columns).toEqual(["series", "line", "time", "value"])
    expect(table.rows[0]).toEqual(["logs", "x", "", ""])
    expect(table.rows).toHaveLength(4)
    expect(table.rows[2]?.[2]).toBe("2026-12-01T10:00:00.000Z")
  })
})

describe("framesToCsv", () => {
  it("is empty for no data", () => {
    expect(framesToCsv([])).toBe("")
  })

  it("quotes separators and neutralises formulas but not numbers", () => {
    const frame = {
      ref: "A",
      fields: [
        {
          name: "text",
          type: "string",
          values: [
            'say "hi", ok',
            "=SUM(A1)",
            "-12.5",
            "+Inf",
            "@user",
            "multi\nline",
          ],
        },
      ],
    } as PreparedFrame
    expect(framesToCsv([frame])).toBe(
      [
        "text",
        '"say ""hi"", ok"',
        "'=SUM(A1)",
        "-12.5",
        "+Inf",
        "'@user",
        '"multi\nline"',
        "",
      ].join("\r\n")
    )
  })
})

describe("framesToCsv formula neutralising", () => {
  it.each([
    ["\tcmd", "'\tcmd"],
    ["\rcmd", '"\'\rcmd"'],
    [" =SUM(A1)", "' =SUM(A1)"],
    ["   @user", "'   @user"],
    [" +cmd", "' +cmd"],
    [" -cmd", "' -cmd"],
    [" -12.5", "' -12.5"],
    ["-12.5", "-12.5"],
    ["+Inf", "+Inf"],
    ["a=b", "a=b"],
    ["plain", "plain"],
  ])("writes %j as %s", (value, written) => {
    const frame = {
      ref: "A",
      fields: [{ name: "text", type: "string", values: [value] }],
    } as PreparedFrame
    expect(framesToCsv([frame])).toBe(`text\r\n${written}\r\n`)
  })
})

describe("panelFileName", () => {
  it.each([
    ["Request rate (p95)", "csv", "request-rate-p95.csv"],
    ["", "png", "panel.png"],
    ["!!!", "png", "panel.png"],
  ])("names %j as %s", (title, extension, name) => {
    expect(panelFileName(title, extension)).toBe(name)
  })
})

describe("column widths", () => {
  it("sizes a column by its longest sampled cell within bounds", () => {
    expect(dataColumnWidth("a", [["b"]], 0)).toBe(64)
    expect(dataColumnWidth("name", [["a".repeat(20)], []], 0)).toBe(178)
    expect(dataColumnWidth("x", [["a".repeat(200)]], 0)).toBe(320)
    const late = [...Array.from({ length: 50 }, () => ["a"]), ["a".repeat(40)]]
    expect(dataColumnWidth("x", late, 0)).toBe(64)
  })

  it.each([
    [[100, 200], 0, [100, 200]],
    [[100, 200], 400, [100, 200]],
    [[100, 300], 200, [100, 100]],
    [[170, 320, 215], 560, [170, 294, 96]],
    [[171, 118, 320], 349, [96, 96, 157]],
    [[300, 300], 150, [64, 86]],
    [[300, 300], 100, [300, 300]],
  ])("fits %j into %i px as %j", (natural, available, fitted) => {
    expect(fitColumnWidths(natural, available)).toEqual(fitted)
  })

  it("keeps a timestamp column readable while a long value column shrinks", () => {
    const [time, value] = fitColumnWidths([170, 320], 400)
    expect(time).toBe(170)
    expect(value).toBe(230)
  })

  it("never returns more than the width it was given once the floors fit", () => {
    const widths = fitColumnWidths([171, 118, 320, 150, 150], 349)
    expect(widths.reduce((sum, width) => sum + width, 0)).toBeLessThanOrEqual(
      349
    )
  })
})

describe("timingReducer", () => {
  it("measures from start to the outcome", () => {
    const started = timingReducer(noTiming, { kind: "start", at: 100 })
    expect(started).toEqual({ startedAt: 100, lastMs: null, failed: false })
    expect(timingReducer(started, { kind: "success", at: 150 })).toEqual({
      startedAt: null,
      lastMs: 50,
      failed: false,
    })
    expect(timingReducer(started, { kind: "error", at: 400 })).toEqual({
      startedAt: null,
      lastMs: 300,
      failed: true,
    })
  })

  it("ignores an outcome it never saw start", () => {
    expect(timingReducer(noTiming, { kind: "success", at: 5 })).toBe(noTiming)
  })
})

describe("frameStats", () => {
  it("counts series, present points, rows and the time span", () => {
    const stats = frameStats([
      series("A", {}, [t1, t0, NaN], [1, null, 3]),
      {
        ref: "B",
        fields: [{ name: "line", type: "string", values: ["x"] }],
      },
    ])
    expect(stats).toEqual({
      frames: 2,
      series: 1,
      points: 2,
      rows: 4,
      minTime: t0,
      maxTime: t1,
    })
  })

  it("has no times for frames without them", () => {
    expect(frameStats([])).toMatchObject({
      frames: 0,
      minTime: null,
      maxTime: null,
    })
  })
})

describe("queryVariables", () => {
  it.each([
    ['rate(x{job="$job"}[5m])', ["job"]],
    ["${job:regex} and [[env]]", ["job", "env"]],
    ["[[env:raw]] $jobs", ["env"]],
    ["$a.b", ["a.b"]],
    ["nothing", []],
  ])("finds the variables used in %s", (text, used) => {
    expect(queryVariables(text, ["job", "env", "a.b"])).toEqual(used)
  })
})
