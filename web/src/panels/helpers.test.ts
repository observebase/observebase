import { describe, expect, it, vi } from "vitest"

import type { AnyReducer, Reducer } from "@/spec"
import {
  dataPanel,
  frame,
  num,
  series,
  str,
  time,
  times,
} from "@/test/panel-frames"

import { createAnchorLayoutStore } from "./anchor-layout"
import {
  clip,
  fit,
  labelsOf,
  msToIso,
  namesLabels,
  positionOf,
  seriesLabels,
} from "./anchors"
import { createFieldResolver } from "./field-config"
import {
  hasData,
  qualifyCollidingLabels,
  seriesLabel,
  uniqueKey,
  withNonFinite,
} from "./frames"
import { reduceItems, reduceOptionsOf } from "./reduce-items"
import {
  anyReducerIds,
  isAnyReducer,
  isCountReducer,
  isReducer,
  reduce,
  reduceAny,
  reducerKind,
  reducerLabel,
} from "./reducers"
import { prepareFrames } from "./transforms"
import {
  logTicks,
  scalePosition,
  symlogTicks,
  valueAxisSettings,
  valueRange,
  type ValueAxisSettings,
} from "./value-axis"

describe("reducers", () => {
  const values = [null, 4, 2, 8, 2, 6]

  it.each<[Reducer, number | null]>([
    ["last", 6],
    ["first", null],
    ["lastNotNull", 6],
    ["firstNotNull", 4],
    ["min", 2],
    ["max", 8],
    ["mean", 4.4],
    ["median", 4],
    ["sum", 22],
    ["count", 5],
    ["countAll", 6],
    ["range", 6],
    ["delta", 14],
    ["diff", 2],
    ["distinctCount", 4],
    ["changeCount", 4],
    ["variance", 5.44],
    ["step", -6],
    ["diffperc", 0.5],
    ["logmin", 2],
    ["p50", 4],
    ["p90", 7.2],
  ])("reduces with %s", (reducer, expected) => {
    const result = reduce(values, reducer)
    if (expected === null) expect(result).toBeNull()
    else expect(result).toBeCloseTo(expected)
  })

  it("reduces the standard deviation and edge cases", () => {
    expect(reduce(values, "stdDev")).toBeCloseTo(Math.sqrt(5.44))
    expect(reduce([], "count")).toBe(0)
    expect(reduce([], "max")).toBeNull()
    expect(reduce(["a"], "max")).toBeNull()
    expect(reduce([1], "step")).toBeNull()
    expect(reduce([0, 5], "diffperc")).toBeNull()
    expect(reduce([-1, 0], "logmin")).toBeNull()
    expect(reduce([1, 2, 3, 4], "median")).toBe(2.5)
    expect(reduce(["a"], "p50")).toBeNull()
  })

  it.each<[AnyReducer, unknown[], unknown]>([
    ["allIsNull", [null, undefined], true],
    ["allIsZero", [0, null, 0], true],
    ["allIsZero", [], false],
    ["allValues", ["a", null, "b", "a"], "a, b, a"],
    ["uniqueValues", ["a", "b", "a"], "a, b"],
    ["allValues", [], null],
    ["max", [1, 3], 3],
  ])("reduces any value with %s", (reducer, input, expected) => {
    expect(reduceAny(input, reducer)).toEqual(expected)
  })

  it("labels and classifies reducers", () => {
    expect([
      reducerLabel("p1"),
      reducerLabel("p2"),
      reducerLabel("p3"),
      reducerLabel("p11"),
      reducerLabel("p21"),
      reducerLabel("p50"),
    ]).toEqual(["1st %", "2nd %", "3rd %", "11th %", "21st %", "50th %"])
    expect(reducerLabel("allValues")).toBe("All values")
    expect(reducerLabel("sum")).toBe("Total")
    expect(reducerKind("allIsNull")).toBe("bool")
    expect(reducerKind("mean")).toBe("number")
    expect(isCountReducer("distinctCount")).toBe(true)
    expect(isReducer("p100")).toBe(false)
    expect(isReducer("toString")).toBe(false)
    expect(isAnyReducer("uniqueValues")).toBe(true)
    expect(anyReducerIds).toContain("p99")
  })
})

describe("frames", () => {
  const wire = frame([time(times(2)), num("v", [1, 2])], {
    name: "up",
    labels: { job: 'a"b', az: "x\\y" },
  })

  it.each([
    [undefined, 1, 'up{az="x\\\\y", job="a\\"b"}'],
    ["{{job}} on {{__name__}} {{missing}}", 2, 'a"b on up  v'],
  ])("labels a series with legend %s", (legend, count, label) => {
    expect(seriesLabel(wire, wire.fields[1] as never, legend, count)).toBe(
      label
    )
  })

  it("labels an unlabelled series by its frame or field name", () => {
    const plain = frame([num("v", [1])])
    expect(seriesLabel(plain, plain.fields[0] as never, undefined, 1)).toBe("v")
    expect(
      seriesLabel(
        { ...plain, name: "n" },
        plain.fields[0] as never,
        undefined,
        1
      )
    ).toBe("n")
  })

  it("qualifies labels shared by several queries and keeps keys unique", () => {
    expect(
      qualifyCollidingLabels([
        { ref: "A", label: "x" },
        { ref: "B", label: "x" },
        { ref: "A", label: "y" },
      ]).map((item) => item.label)
    ).toEqual(["A: x", "B: x", "y"])
    const seen = new Map<string, number>()
    expect(["a", "a", "a#1", "a"].map((key) => uniqueKey(seen, key))).toEqual([
      "a",
      "a#1",
      "a#1#1",
      "a#2",
    ])
  })

  it("restores non-finite values and tells whether frames hold data", () => {
    const sent = frame([
      {
        name: "v",
        type: "number",
        values: [null, null, null, 1],
        entities: { nan: [0], inf: [1], neg_inf: [2, 7] },
      },
    ])
    expect(withNonFinite([sent])[0]?.fields[0]?.values).toEqual([
      Number.NaN,
      Infinity,
      -Infinity,
      1,
    ])
    expect(hasData([frame([time([1]), num("v", [null])])])).toBe(false)
    expect(hasData([frame([str("s", ["x"])])])).toBe(true)
  })
})

describe("reduce items", () => {
  const panel = dataPanel("stat", { datasource: "pg" })
  const frames = prepareFrames(panel, [
    frame([
      time(times(2)),
      str("host", ["a", "b"]),
      num("cpu", [1, 2]),
      num("mem", [3, null]),
      str("state", ["up", "down"]),
    ]),
  ])
  const fields = createFieldResolver(panel)

  it.each([
    [
      {},
      [
        ["cpu", 2],
        ["mem", 3],
      ],
    ],
    [{ reduce: "first", fields: "state" }, [["state", "up"]]],
    [
      { reduce: "lastNotNull", fields: "/^(cpu|state)$/" },
      [
        ["cpu", 2],
        ["state", "down"],
      ],
    ],
    [{ fields: "/(/" }, []],
    [{ allValues: true, fields: "cpu", limit: 1 }, [["a", 1]]],
  ])("reduces fields with %o", (display, expected) => {
    const items = reduceItems(
      frames,
      fields,
      reduceOptionsOf("stat", display),
      "UTC"
    )
    expect(items.map((item) => [item.label, item.raw])).toEqual(expected)
  })

  it("names labelled series by the label values that differ, like a legend", () => {
    const labelled = dataPanel("bargauge", { datasource: "prom" })
    const items = reduceItems(
      prepareFrames(labelled, [
        series({ service_name: "ad", job: "otel" }, [1]),
        series({ service_name: "cart", job: "otel" }, [2]),
      ]),
      createFieldResolver(labelled),
      reduceOptionsOf("bargauge", {}),
      "UTC"
    )
    expect(items.map((item) => item.label)).toEqual(["ad", "cart"])
  })
})

describe("value axes", () => {
  const settings = (extra: Partial<ValueAxisSettings>): ValueAxisSettings => ({
    ...valueAxisSettings({
      axis: "left",
      axisBorder: false,
      axisColor: "text",
      scale: "linear",
      logBase: 10,
      axisCenteredZero: false,
    }),
    ...extra,
  })

  it.each([
    [{}, [0, 10]],
    [{ softMin: -5, softMax: 20 }, [-5, 20]],
    [{ centeredZero: true }, [-10, 10]],
    [{ scale: "log" as const }, [1, 10]],
  ])("ranges an axis with %o", (extra, range) => {
    expect(valueRange([0, 10], 2, settings(extra))).toEqual(range)
  })

  it("positions values on linear, log and symlog scales", () => {
    expect(
      scalePosition(5, 0, 10, {
        kind: "linear",
        logBase: 10,
        linearThreshold: 1,
      })
    ).toBe(0.5)
    expect(
      scalePosition(10, 1, 100, {
        kind: "log",
        logBase: 10,
        linearThreshold: 1,
      })
    ).toBe(0.5)
    expect(
      scalePosition(-1, 1, 100, {
        kind: "log",
        logBase: 10,
        linearThreshold: 1,
      })
    ).toBe(0)
    expect(
      scalePosition(0, -10, 10, {
        kind: "symlog",
        logBase: 10,
        linearThreshold: 1,
      })
    ).toBe(0.5)
    expect(
      scalePosition(3, 3, 3, {
        kind: "linear",
        logBase: 10,
        linearThreshold: 1,
      })
    ).toBe(0)
  })

  it("ticks log and symlog axes", () => {
    expect(logTicks(0.01, 100, 10, 10)).toEqual([0.01, 0.1, 1, 10, 100])
    expect(logTicks(1, 1024, 2, 3)).toEqual([1, 16, 256])
    expect(logTicks(0, 10, 10, 5)).toEqual([])
    expect(symlogTicks(-100, 100, 1, 7)).toEqual([-100, -10, -1, 0, 1, 10, 100])
  })
})

describe("anchors", () => {
  it("clips text and labels and positions points as shares", () => {
    expect(clip("x".repeat(300))).toHaveLength(200)
    expect(
      Object.keys(
        labelsOf(
          Array.from({ length: 20 }, (_, i) => [`k${String(i)}`, "v"] as const)
        )
      )
    ).toHaveLength(16)
    expect(
      labelsOf([
        ["", "skip"],
        ["a", "b"],
      ])
    ).toEqual({ a: "b" })
    expect(seriesLabels(undefined, "cpu")).toEqual({ name: "cpu" })
    expect(positionOf({ x: 50, y: 500 }, { width: 100, height: 0 })).toEqual({
      x: 0.5,
      y: 0,
    })
    expect(msToIso(Number.NaN)).toBeNull()
    expect(namesLabels({}, { a: "b" })).toBe(false)
    expect(namesLabels({ a: "b" }, { a: "b", c: "d" })).toBe(true)
  })

  it("drops trailing labels until an anchor fits", () => {
    const row = Object.fromEntries(
      Array.from({ length: 16 }, (_, i) => [`key${String(i)}`, "v".repeat(150)])
    )
    const fitted = fit({ kind: "row", pos: { x: 0, y: 0 }, row })
    expect(Object.keys(fitted?.row ?? {}).length).toBeLessThan(16)
    expect(
      fit({ kind: "time", pos: { x: 0, y: 0 }, from: "x".repeat(2000) })
    ).toBeNull()
  })

  it("publishes a layout only when it changes and clears it only for its own type", () => {
    const store = createAnchorLayoutStore()
    const listener = vi.fn()
    const stop = store.subscribe(listener)
    const layout = { a: 1 }
    store.publish("stat", layout)
    store.publish("stat", layout)
    store.publish("gauge", null)
    expect(store.current()).toEqual({ type: "stat", layout })
    store.publish("stat", null)
    expect(store.current()).toBeNull()
    expect(listener).toHaveBeenCalledTimes(2)
    stop()
  })
})
