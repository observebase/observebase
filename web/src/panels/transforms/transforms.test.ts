import { describe, expect, it } from "vitest"

import type { WireFrame } from "@/dashboards/queries"
import type { DataPanel, Transform } from "@/spec"
import {
  bool,
  columns,
  dataPanel,
  frame,
  minute,
  num,
  other,
  series,
  str,
  t0,
  time,
} from "@/test/panel-frames"

import type { Gazetteers } from "../geomap/gazetteer/lookup"
import { adhocFiltersOf, filterByAdhoc } from "./ad-hoc-filter"
import { applyTransforms, prepareFrames, type PreparedFrame } from "./index"
import { gazetteersNeeded } from "./location"
import { reusedFilterOf, reusePanel } from "./reuse-panel"

const [t1, t2, t3, t4] = [t0, t0 + minute, t0 + 2 * minute, t0 + 3 * minute]
const twoSeries = [
  series({ job: "api", instance: "a" }, [1, 2, null, 4]),
  series({ job: "web", instance: "b" }, [5, 6, 7, 8], { ref: "B" }),
]
const hosts = [
  frame([
    str("host", ["a", "b", "a", "c"]),
    num("cpu", [1, 5, 3, 2]),
    num("mem", [10, 20, 30, 40]),
  ]),
]
const cities = [
  frame([
    str("name", ["Paris", "Berlin"]),
    num("lat", [48.85, 52.52]),
    num("lon", [2.35, 13.4]),
  ]),
]
const gazetteers: Gazetteers = {
  countries: {
    find: (value) => (value === "FR" ? { lon: 2, lat: 46 } : null),
  },
}

function run(
  transform: Transform | Transform[],
  wire: WireFrame[],
  vars: Record<string, string[]> = {},
  panel: Partial<DataPanel> = {}
): PreparedFrame[] {
  return prepareFrames(
    dataPanel("table", {
      ...panel,
      transform: Array.isArray(transform) ? transform : [transform],
    }),
    wire,
    undefined,
    undefined,
    vars,
    gazetteers
  )
}

describe("transforms that reshape fields", () => {
  it.each<[string, Transform, WireFrame[], Record<string, unknown[]>[]]>([
    [
      "merge joins series into one table with label columns",
      { type: "merge" },
      twoSeries,
      [
        {
          Time: [t1, t2, t3, t4, t1, t2, t3, t4],
          instance: ["a", "a", "a", "a", "b", "b", "b", "b"],
          job: ["api", "api", "api", "api", "web", "web", "web", "web"],
          Value: [1, 2, null, 4, 5, 6, 7, 8],
        },
      ],
    ],
    [
      "seriesToRows lists every point newest first with its metric",
      { type: "seriesToRows" },
      twoSeries,
      [
        {
          Time: [t4, t4, t3, t3, t2, t2, t1, t1],
          Metric: [
            '{instance="a", job="api"}',
            '{instance="b", job="web"}',
            '{instance="a", job="api"}',
            '{instance="b", job="web"}',
            '{instance="a", job="api"}',
            '{instance="b", job="web"}',
            '{instance="a", job="api"}',
            '{instance="b", job="web"}',
          ],
          Value: [4, 8, null, 7, 2, 6, 1, 5],
        },
      ],
    ],
    [
      "organize drops, renames and orders fields",
      {
        type: "organize",
        exclude: ["mem"],
        rename: { cpu: "CPU" },
        order: ["CPU", "host"],
      },
      hosts,
      [{ CPU: [1, 5, 3, 2], host: ["a", "b", "a", "c"] }],
    ],
    [
      "organize keeps only included fields",
      { type: "organize", include: ["host", "mem"], exclude: ["mem"] },
      hosts,
      [{ host: ["a", "b", "a", "c"] }],
    ],
    [
      "reduce makes one row per series",
      { type: "reduce", reducers: ["max", "mean"] },
      twoSeries,
      [
        {
          Field: ['{instance="a", job="api"}', '{instance="b", job="web"}'],
          Max: [4, 8],
          Mean: [7 / 3, 6.5],
        },
      ],
    ],
    [
      "reduce in reduceFields mode keeps frames and adds label fields",
      {
        type: "reduce",
        reducers: ["max"],
        mode: "reduceFields",
        labelsToFields: true,
      },
      twoSeries,
      [
        { Value: [4], instance: ["a"], job: ["api"] },
        { Value: [8], instance: ["b"], job: ["web"] },
      ],
    ],
    [
      "reduce answers the non-number reducers",
      {
        type: "reduce",
        reducers: ["allIsNull", "allIsZero", "allValues", "uniqueValues"],
      },
      [frame([bool("ok", [true, false]), num("v", [0, 0])])],
      [
        {
          Field: ["v"],
          "All nulls": [false],
          "All zeros": [true],
          "All values": ["0, 0"],
          "All unique values": ["0"],
        },
      ],
    ],
    [
      "reduce takes only the named fields, time and labels when asked",
      {
        type: "reduce",
        reducers: ["first"],
        fieldsRegex: "/^c/",
        includeTime: true,
        labelsToFields: true,
      },
      [frame([time([t1, t2]), num("cpu", [1, 2]), num("mem", [3, 4])])],
      [{ Field: ["Time", "cpu"], First: [t1, 1] }],
    ],
    [
      "joinByField lines series up on time",
      { type: "joinByField" },
      twoSeries,
      [
        {
          Time: [t1, t2, t3, t4],
          '{instance="a", job="api"}': [1, 2, null, 4],
          '{instance="b", job="web"}': [5, 6, 7, 8],
        },
      ],
    ],
    [
      "joinByField inner keeps only matching keys",
      { type: "joinByField", field: "host", mode: "inner" },
      [
        ...hosts,
        frame([str("host", ["a", "c"]), num("disk", [1, 2])], { ref: "B" }),
      ],
      [{ host: ["a", "c"], cpu: [1, 2], mem: [10, 40], disk: [1, 2] }],
    ],
    [
      "joinByField outerTabular pairs every match in row order",
      { type: "joinByField", field: "host", mode: "outerTabular" },
      [
        ...hosts,
        frame([str("host", ["a", "z"]), num("disk", [1, 2])], { ref: "B" }),
      ],
      [
        {
          host: ["a", "b", "a", "c", "z"],
          cpu: [1, 5, 3, 2, null],
          mem: [10, 20, 30, 40, null],
          disk: [1, null, 1, null, 2],
        },
      ],
    ],
    [
      "filterFieldsByName keeps included names and patterns minus excluded",
      {
        type: "filterFieldsByName",
        include: ["host"],
        includeRegex: "c.*",
        exclude: ["mem"],
      },
      hosts,
      [{ host: ["a", "b", "a", "c"], cpu: [1, 5, 3, 2] }],
    ],
    [
      "filterFieldsByName adds the fields a variable names",
      { type: "filterFieldsByName", variable: "cols", excludeRegex: "/^h/" },
      hosts,
      [{ cpu: [1, 5, 3, 2] }],
    ],
    [
      "sortBy sorts descending, then by further keys",
      { type: "sortBy", field: "host", desc: true, then: [{ field: "cpu" }] },
      hosts,
      [
        {
          host: ["c", "b", "a", "a"],
          cpu: [2, 5, 1, 3],
          mem: [40, 20, 10, 30],
        },
      ],
    ],
    [
      "limit keeps the first rows",
      { type: "limit", count: 2 },
      hosts,
      [{ host: ["a", "b"], cpu: [1, 5], mem: [10, 20] }],
    ],
    [
      "limit reads its count from a variable",
      { type: "limit", count: "${rows}" },
      hosts,
      [{ host: ["a"], cpu: [1], mem: [10] }],
    ],
    [
      "limit keeps everything for an unselected variable",
      { type: "limit", count: "${missing}" },
      hosts,
      columns(hosts),
    ],
    [
      "convertFieldType turns text into numbers and numbers into text",
      {
        type: "convertFieldType",
        conversions: [
          { field: "cpu", to: "string" },
          { field: "host", to: "number" },
        ],
      },
      hosts,
      [
        {
          host: [null, null, null, null],
          cpu: ["1", "5", "3", "2"],
          mem: [10, 20, 30, 40],
        },
      ],
    ],
    [
      "convertFieldType parses dates, booleans and joins lists",
      {
        type: "convertFieldType",
        conversions: [
          { field: "when", to: "time", dateFormat: "YYYY-MM-DD" },
          { field: "flag", to: "boolean" },
          { field: "list", to: "string", joinWith: "|" },
        ],
      },
      [
        frame([
          str("when", ["2026-01-02", "bad"]),
          str("flag", ["true", "0"]),
          other("list", [["a", "b"], null]),
        ]),
      ],
      [
        {
          when: [Date.parse("2026-01-02T00:00:00Z"), null],
          flag: [true, null],
          list: ["a|b", null],
        },
      ],
    ],
    [
      "formatString changes case",
      { type: "formatString", field: "name", format: "upper" },
      [frame([str("name", ["hello world", " x_y "])])],
      [{ name: ["HELLO WORLD", " X_Y "] }],
    ],
    [
      "formatString takes a substring",
      {
        type: "formatString",
        field: "name",
        format: "substring",
        start: 1,
        end: 3,
      },
      [frame([str("name", ["hello world", " x_y "])])],
      [{ name: ["el", "x_"] }],
    ],
    [
      "formatTime writes times as text",
      {
        type: "formatTime",
        field: "Time",
        format: "YYYY-MM-DD HH:mm",
        utc: true,
      },
      [series({}, [1, 2])],
      [{ Time: ["2026-11-21 10:00", "2026-11-21 10:01"], Value: [1, 2] }],
    ],
    [
      "renameByRegex rewrites field names",
      { type: "renameByRegex", regex: "(c)pu", renameTo: "$1PU" },
      hosts,
      [
        {
          host: ["a", "b", "a", "c"],
          cPU: [1, 5, 3, 2],
          mem: [10, 20, 30, 40],
        },
      ],
    ],
    [
      "filterByValue keeps rows matching any filter",
      {
        type: "filterByValue",
        keep: "include",
        match: "any",
        filters: [
          { field: "cpu", op: "gt", value: 2 },
          { field: "host", op: "regex", value: "c" },
        ],
      },
      hosts,
      [{ host: ["b", "a", "c"], cpu: [5, 3, 2], mem: [20, 30, 40] }],
    ],
    [
      "filterByValue drops rows matching every filter",
      {
        type: "filterByValue",
        keep: "exclude",
        match: "all",
        filters: [
          { field: "cpu", op: "range", from: 1, to: 3 },
          { field: "mem", op: "notNull" },
        ],
      },
      hosts,
      [{ host: ["b"], cpu: [5], mem: [20] }],
    ],
    [
      "filterByRefId keeps the named queries",
      { type: "filterByRefId", include: ["B"] },
      twoSeries,
      [{ Time: [t1, t2, t3, t4], Value: [5, 6, 7, 8] }],
    ],
    [
      "extractFields reads JSON paths",
      {
        type: "extractFields",
        field: "body",
        format: "json",
        paths: [{ path: "a.b", alias: "deep" }],
      },
      [frame([str("body", ['{"a":{"b":1},"c":"x"}', "nope"])])],
      [{ body: ['{"a":{"b":1},"c":"x"}', "nope"], deep: [1, null] }],
    ],
    [
      "extractFields detects JSON and key-value text and can replace",
      { type: "extractFields", field: "body", replace: true },
      [frame([str("body", ['{"x":1,"y":"z"}', "k=v other=2"])])],
      [{ x: [1, null], y: ["z", null], k: [null, "v"], other: [null, 2] }],
    ],
    [
      "extractFields reads quoted key-value pairs",
      { type: "extractFields", field: "body", format: "kvp" },
      [frame([str("body", ["k=v other=2", 'a="b c"'])])],
      [
        {
          body: ["k=v other=2", 'a="b c"'],
          k: ["v", null],
          other: [2, null],
          a: [null, "b c"],
        },
      ],
    ],
    [
      "extractFields splits on a delimiter",
      {
        type: "extractFields",
        field: "body",
        format: "delimiter",
        delimiter: ",",
      },
      [frame([str("body", ["1,2,3", "4,5"])])],
      [{ body: ["1,2,3", "4,5"], 1: [1, 4], 2: [2, 5], 3: [3, null] }],
    ],
    [
      "extractFields reads named regex groups",
      {
        type: "extractFields",
        field: "body",
        format: "regexp",
        regex: "(?<user>\\w+)@(?<host>\\w+)",
      },
      [frame([str("body", ["bob@box", "nope"])])],
      [{ body: ["bob@box", "nope"], user: ["bob", null], host: ["box", null] }],
    ],
    [
      "labelsToFields names the value after a label",
      {
        type: "labelsToFields",
        valueLabel: "job",
        include: ["job", "instance"],
      },
      twoSeries,
      [
        {
          Time: [t1, t2, t3, t4],
          api: [1, 2, null, 4],
          instance: ["a", "a", "a", "a"],
        },
        {
          Time: [t1, t2, t3, t4],
          web: [5, 6, 7, 8],
          instance: ["b", "b", "b", "b"],
        },
      ],
    ],
    [
      "labelsToFields lists labels as rows",
      { type: "labelsToFields", mode: "rows" },
      twoSeries,
      [
        { label: ["instance", "job"], value: ["a", "api"] },
        { label: ["instance", "job"], value: ["b", "web"] },
      ],
    ],
    [
      "joinByLabels makes one column per value label",
      { type: "joinByLabels", value: "job", on: ["instance"] },
      [
        series({ job: "api", instance: "a" }, [1]),
        series({ job: "web", instance: "a" }, [2]),
        series({ job: "api", instance: "b" }, [3]),
      ],
      [{ Time: [t1, t1], instance: ["a", "b"], api: [1, 3], web: [2, null] }],
    ],
    [
      "partitionByValues splits rows into labelled frames",
      { type: "partitionByValues", fields: ["host"] },
      hosts,
      [
        { cpu: [1, 3], mem: [10, 30] },
        { cpu: [5], mem: [20] },
        { cpu: [2], mem: [40] },
      ],
    ],
    [
      "prepareTimeSeries many splits a wide frame per value",
      { type: "prepareTimeSeries", format: "many" },
      [frame([time([t1, t2]), num("a", [1, 2]), num("b", [3, 4])])],
      [
        { Time: [t1, t2], a: [1, 2] },
        { Time: [t1, t2], b: [3, 4] },
      ],
    ],
    [
      "timeSeriesTable keeps a trend and a stat per series",
      { type: "timeSeriesTable", stats: { A: "mean" } },
      twoSeries,
      [
        {
          instance: ["a"],
          job: ["api"],
          "Trend #A": [[1, 2, null, 4]],
          "Value #A": [7 / 3],
        },
        {
          instance: ["b"],
          job: ["web"],
          "Trend #B": [[5, 6, 7, 8]],
          "Value #B": [8],
        },
      ],
    ],
    [
      "concatenate puts every field side by side",
      { type: "concatenate", nameMode: "drop" },
      [frame([num("a", [1])]), frame([num("b", [2, 3])], { ref: "B" })],
      [{ a: [1, null], b: [2, 3] }],
    ],
    [
      "groupBy aggregates per key",
      {
        type: "groupBy",
        by: ["host"],
        aggregate: [{ field: "cpu", reducers: ["sum", "count"] }],
      },
      hosts,
      [
        {
          host: ["a", "b", "c"],
          "cpu (sum)": [4, 5, 2],
          "cpu (count)": [2, 1, 1],
        },
      ],
    ],
    [
      "groupingToMatrix makes a pivot with empty cells filled",
      {
        type: "groupingToMatrix",
        column: "host",
        row: "dc",
        value: "cpu",
        empty: "zero",
      },
      [
        frame([
          str("host", ["a", "b", "a"]),
          str("dc", ["x", "x", "y"]),
          num("cpu", [1, 2, 3]),
        ]),
      ],
      [{ "dc\\host": ["x", "y"], a: [1, 3], b: [2, 0] }],
    ],
    [
      "heatmap counts values into buckets",
      { type: "heatmap", yBuckets: { mode: "count", value: 2 } },
      twoSeries,
      [
        {
          xMin: [t1, t2, t4, t1, t2, t3, t4],
          yMin: [1, 1, 1, 4.5, 4.5, 4.5, 4.5],
          yMax: [4.5, 4.5, 4.5, 8, 8, 8, 8],
          count: [1, 1, 1, 1, 1, 1, 1],
        },
      ],
    ],
    [
      "histogram counts each series into a bucket count",
      { type: "histogram", bucketCount: 2 },
      hosts,
      [{ xMin: [1, 20.5], xMax: [20.5, 40], cpu: [4, 0], mem: [2, 2] }],
    ],
    [
      "histogram combines series into one count",
      { type: "histogram", bucketSize: 10, combine: true },
      hosts,
      [{ xMin: [0, 10, 20, 30], xMax: [10, 20, 30, 40], Count: [4, 1, 1, 2] }],
    ],
    [
      "transpose turns fields into rows",
      { type: "transpose" },
      hosts,
      [
        {
          Field: ["host", "cpu", "mem"],
          "Value 1": ["a", 1, 10],
          "Value 2": ["b", 5, 20],
          "Value 3": ["a", 3, 30],
          "Value 4": ["c", 2, 40],
        },
      ],
    ],
    [
      "spatial calculates the distance from the previous row",
      { type: "spatial", action: "calculate", calc: "distance" },
      cities,
      [
        {
          ...columns(cities)[0],
          Distance: [null, expect.closeTo(877677.7396, 3)],
        },
      ],
    ],
    [
      "fieldLookup adds coordinates from the gazetteer",
      { type: "fieldLookup" },
      [frame([str("country", ["FR", "zz"]), num("v", [1, 2])])],
      [{ country: ["FR", "zz"], v: [1, 2], lat: [46, null], lon: [2, null] }],
    ],
  ])("%s", (_name, transform, wire, expected) => {
    expect(
      columns(run(transform, wire, { cols: ["cpu"], rows: ["1"] }))
    ).toEqual(expected)
  })
})

describe("transforms that set names, labels and config", () => {
  it("partitionByValues labels each frame with its key", () => {
    expect(
      run({ type: "partitionByValues", fields: ["host"] }, hosts).map(
        (f) => f.labels
      )
    ).toEqual([{ host: "a" }, { host: "b" }, { host: "c" }])
  })

  it.each([
    ["name", ["a", "b", "c"]],
    ["append", ["a", "b", "c"]],
  ] as const)(
    "partitionByValues naming %s names each frame",
    (naming, names) => {
      const out = run(
        {
          type: "partitionByValues",
          fields: ["host"],
          keepFields: true,
          naming,
        },
        hosts
      )
      expect(out.map((f) => f.name)).toEqual(names)
      expect(columns(out)[0]).toEqual({
        host: ["a", "a"],
        cpu: [1, 3],
        mem: [10, 30],
      })
    }
  )

  it("rowsToFields makes one field per row with its config", () => {
    const [out] = run(
      {
        type: "rowsToFields",
        mappings: [
          { field: "n", to: "name" },
          { field: "v", to: "value" },
          { field: "u", to: "unit" },
        ],
      },
      [
        frame([
          str("n", ["cpu", "mem"]),
          num("v", [1, 2]),
          str("u", ["percent", "bytes"]),
        ]),
      ]
    )
    expect(out?.fields.map((f) => [f.name, f.values, f.config])).toEqual([
      ["cpu", [1], { unit: "percent" }],
      ["mem", [2], { unit: "bytes" }],
    ])
  })

  it("configFromData copies config from another query and drops it", () => {
    const out = run(
      {
        type: "configFromData",
        configQuery: "B",
        mappings: [
          { field: "max", to: "max" },
          { field: "u", to: "unit" },
        ],
      },
      [
        frame([num("v", [1, 2])]),
        frame([num("max", [100]), str("u", ["percent"])], { ref: "B" }),
      ]
    )
    expect(out.map((f) => f.fields.map((x) => [x.name, x.config]))).toEqual([
      [["v", { max: 100, unit: "percent" }]],
    ])
  })

  it("concatenate can name fields after their frame in a label", () => {
    const [out] = run(
      { type: "concatenate", nameMode: "label", nameLabel: "src" },
      [
        frame([num("a", [1])], { name: "one" }),
        frame([num("a", [2, 3])], { name: "two", ref: "B" }),
      ]
    )
    expect(out?.fields.map((f) => f.seriesName)).toEqual([
      'one{src="one"}',
      'two{src="two"}',
    ])
  })

  it("groupToNestedTable keeps each group's rows as a nested frame", () => {
    const [out] = run(
      {
        type: "groupToNestedTable",
        by: ["host"],
        aggregate: [{ field: "cpu", reducers: ["max"] }],
      },
      hosts
    )
    const nested = out?.fields[2]
    expect(out?.fields.map((f) => f.name)).toEqual([
      "host",
      "cpu (max)",
      "Nested frames",
    ])
    expect(columns(nested?.values as PreparedFrame[])).toEqual([
      { cpu: [1, 3], mem: [10, 30] },
      { cpu: [5], mem: [20] },
      { cpu: [2], mem: [40] },
    ])
  })

  it.each<[string, Transform, number[]]>([
    ["linear", { type: "regression", predictions: 3 }, [2, 5, 8]],
    [
      "polynomial",
      {
        type: "regression",
        model: "polynomial",
        degree: 2,
        x: "x",
        y: "y",
        predictions: 3,
      },
      [1, 6.25, 16],
    ],
  ])("regression adds a %s fit", (_model, transform, predicted) => {
    const out = run(transform, [
      frame([
        num("x", [1, 2, 3, 4]),
        num(
          "y",
          [1, 4, 9, 16].map((v, i) => (_model === "linear" ? 2 * (i + 1) : v))
        ),
      ]),
    ])
    expect(out).toHaveLength(2)
    expect(out[1]?.fields[0]?.values).toEqual([1, 2.5, 4])
    out[1]?.fields[1]?.values.forEach((value, i) =>
      expect(value).toBeCloseTo(predicted[i] ?? Number.NaN)
    )
  })

  it.each<[string, Transform, Record<string, unknown[]>[]]>([
    [
      "prepare adds nothing when lat and lon exist",
      { type: "spatial" },
      columns(cities),
    ],
    [
      "asLine keeps the located rows",
      { type: "spatial", action: "modify", modify: "asLine" },
      columns(cities),
    ],
    [
      "lineBuilder draws a line per row to the target",
      {
        type: "spatial",
        action: "modify",
        source: { mode: "coords", latitude: "lat", longitude: "lon" },
        target: { mode: "lookup", lookup: "to" },
      },
      [
        {
          name: ["Paris", "Paris"],
          lat: [48.85, 46],
          lon: [2.35, 2],
          to: ["FR", "FR"],
        },
      ],
    ],
    [
      "calculate heading",
      { type: "spatial", action: "calculate", field: "dir" },
      [{ ...columns(cities)[0], dir: [null, expect.closeTo(58.1, 1)] }],
    ],
    [
      "calculate area needs three corners",
      { type: "spatial", action: "calculate", calc: "area" },
      [{ ...columns(cities)[0], Area: [null, null] }],
    ],
  ])("spatial %s", (_name, transform, expected) => {
    const wire = _name.startsWith("lineBuilder")
      ? [frame([...cities[0]!.fields, str("to", ["FR", "nowhere"])])]
      : cities
    expect(columns(run(transform, wire))).toEqual(expected)
  })

  it("spatial calculates the area the rows outline", () => {
    const [out] = run({ type: "spatial", action: "calculate", calc: "area" }, [
      frame([num("lat", [0, 0, 1]), num("lon", [0, 1, 0])]),
    ])
    const area = out?.fields[2]
    expect(area?.config).toEqual({ unit: "areaM2" })
    expect(area?.values[0]).toBeCloseTo(6.18e9, -8)
    expect(new Set(area?.values).size).toBe(1)
  })

  it("leaves frames it cannot locate unchanged", () => {
    const wire = [frame([num("v", [1])])]
    expect(columns(run({ type: "spatial" }, wire))).toEqual(columns(wire))
    expect(columns(run({ type: "fieldLookup" }, wire))).toEqual(columns(wire))
  })

  it("names the gazetteers its transforms need", () => {
    expect(
      gazetteersNeeded([
        { type: "fieldLookup", gazetteer: "usa-states" },
        { type: "spatial", source: { mode: "lookup" } },
        { type: "merge" },
      ])
    ).toEqual(expect.arrayContaining(["usa-states", "countries"]))
    expect(gazetteersNeeded(undefined)).toEqual([])
  })
})

describe("applyTransforms", () => {
  it("applies a scoped transform only to the named queries", () => {
    const out = run(
      { type: "reduce", reducers: ["last"], queries: ["B"] },
      twoSeries
    )
    expect(columns(out)).toEqual([
      columns([twoSeries[0]!])[0],
      { Field: ['{instance="b", job="web"}'], Last: [8] },
    ])
  })

  it("copies frames when no frame belongs to the scoped queries", () => {
    const frames = prepareFrames(dataPanel("table"), twoSeries)
    const out = applyTransforms(frames, [{ type: "merge", queries: ["Z"] }])
    expect(columns(out)).toEqual(columns(frames))
    expect(out[0]).not.toBe(frames[0])
  })

  it("never mutates the frames it is given", () => {
    const frames = prepareFrames(dataPanel("table"), hosts)
    const before = JSON.stringify(frames)
    applyTransforms(frames, [
      { type: "sortBy", field: "cpu" },
      { type: "calculateField", alias: "x", expr: "cpu * 2" },
      { type: "organize", rename: { cpu: "c" } },
    ])
    expect(JSON.stringify(frames)).toBe(before)
  })
})

describe("query formats", () => {
  it("flattens a table-format query into one frame with a label column", () => {
    const out = prepareFrames(
      dataPanel("table", { queries: [{ query: "q", format: "table" }] }),
      twoSeries.map((f) => ({ ...f, ref: "A" }))
    )
    expect(columns(out)).toEqual([
      {
        Time: [t1, t2, t3, t4, t1, t2, t3, t4],
        instance: ["a", "a", "a", "a", "b", "b", "b", "b"],
        job: ["api", "api", "api", "api", "web", "web", "web", "web"],
        Value: [1, 2, null, 4, 5, 6, 7, 8],
      },
    ])
  })

  it("names each table's value after its query when there are several", () => {
    const out = prepareFrames(
      dataPanel("table", {
        queries: [
          { query: "a", format: "table", legend: "{{job}}" },
          { query: "b", format: "table" },
          { query: "c" },
        ],
      }),
      [
        series({ job: "api" }, [1], { name: "up" }),
        frame([str("host", ["x"]), num("Value", [2])], { ref: "B" }),
        series({}, [3], { ref: "C" }),
      ]
    )
    expect(out.map((f) => f.fields.map((x) => x.name))).toEqual([
      ["Time", "__name__", "job", "Value #A"],
      ["host", "Value #B"],
      ["Time", "Value"],
    ])
    expect(out[0]?.fields[3]?.seriesName).toBe("api")
  })
})

describe("series names", () => {
  it.each<[string, Partial<DataPanel>, WireFrame[], string[]]>([
    [
      "Prometheus series take the metric and labels",
      {},
      [series({ job: 'a"b\n' }, [1], { name: "up" })],
      ['up{job="a\\"b\\n"}'],
    ],
    [
      "a legend renders labels",
      { queries: [{ query: "q", legend: "{{ job }}-{{missing}}" }] },
      [series({ job: "api" }, [1])],
      ["api-"],
    ],
    [
      "an automatic legend keeps only what differs",
      { queries: [{ query: "q", legend: "__auto" }] },
      [series({ job: "api" }, [1]), series({ job: "web" }, [1])],
      ["api", "web"],
    ],
    [
      "an empty label set falls back to the query",
      {},
      [series({}, [1])],
      ["q"],
    ],
    [
      "SQL frames name fields after the column and the frame",
      {},
      [
        frame([str("host", ["a"]), num("cpu", [1]), num("mem", [2])]),
        frame([num("cpu", [3])], { ref: "B", labels: { dc: "x" } }),
      ],
      ["A cpu", "A mem", "B cpu x"],
    ],
    [
      "repeated column names are numbered",
      {},
      [frame([str("host", ["a"]), num("v", [1]), num("v", [2])])],
      ["v 1", "v 2"],
    ],
  ])("%s", (_name, panel, wire, names) => {
    const out = prepareFrames(dataPanel("timeseries", panel), wire)
    expect(
      out.flatMap((f) =>
        f.fields.filter((x) => x.type === "number").map((x) => x.seriesName)
      )
    ).toEqual(names)
  })

  it("uses the datasource type when it is known", () => {
    const out = prepareFrames(
      dataPanel("timeseries", {
        queries: [{ query: "q", legend: "{{host}}" }],
      }),
      [
        frame([time([t1]), num("Value", [1]), num("Other", [2])], {
          labels: { host: "h" },
        }),
      ],
      () => "clickhouse"
    )
    expect(out[0]?.fields.map((x) => x.seriesName)).toEqual([
      undefined,
      "h Value",
      "h Other",
    ])
  })
})

describe("ad hoc filters", () => {
  const scopes = adhocFiltersOf(
    [
      {
        type: "adhoc",
        name: "f",
        datasource: "ds",
        baseFilters: [{ key: "host", operator: "!=", value: "c" }],
      },
      { type: "constant", name: "k", value: "v" },
    ],
    { f: ["cpu|>|4", "|host|=~|a", "mem|<|35"] }
  )

  it("reads the base filters and the selected filters as scopes", () => {
    expect(scopes).toHaveLength(2)
  })

  it("keeps the rows that pass every scope", () => {
    const frames = prepareFrames(dataPanel("table"), hosts)
    expect(columns(filterByAdhoc(frames, scopes))).toEqual([
      { host: ["a", "b", "a"], cpu: [1, 5, 3], mem: [10, 20, 30] },
    ])
  })

  it("leaves frames without the filtered keys unchanged", () => {
    const frames = prepareFrames(dataPanel("table"), [frame([num("x", [1])])])
    expect(filterByAdhoc(frames, scopes)[0]).toBe(frames[0])
    expect(filterByAdhoc(frames, [])).toBe(frames)
  })

  it("applies a reused panel's filter after its transforms", () => {
    const source = dataPanel("table", {
      id: "src",
      datasource: "prom",
      interval: "1m",
      transform: [{ type: "sortBy", field: "cpu" }],
    })
    const panel = dataPanel("table", {
      queries: [
        { source: { panel: "src", withTransforms: true, adHocFilters: true } },
      ],
      transform: [{ type: "limit", count: 1 }],
    })
    const reused = reusePanel(panel, source)
    expect(reused.datasource).toBe("prom")
    expect(reused.interval).toBe("1m")
    expect(reused.transform).toEqual([
      { type: "sortBy", field: "cpu" },
      { type: "limit", count: 1 },
    ])
    const filter = reusedFilterOf(
      panel,
      source,
      [{ type: "adhoc", name: "f", datasource: "ds" }],
      { f: ["host|=|a"] }
    )
    expect(filter?.after).toBe(1)
    expect(columns(prepareFrames(reused, hosts, undefined, filter))).toEqual([
      { host: ["a"], cpu: [1], mem: [10] },
    ])
    expect(reusePanel(dataPanel("table"), source).queries).toEqual([
      { query: "q" },
    ])
    expect(reusedFilterOf(panel, source, [], {})).toBeUndefined()
  })
})

describe("calculateField", () => {
  const values = [
    frame([
      time([t1, t2, t3, t4]),
      num("a", [1, -2.5, null, 4]),
      num("b", [2, 0, 1, 4]),
    ]),
  ]

  it.each<
    [
      string,
      Omit<Extract<Transform, { type: "calculateField" }>, "type" | "alias">,
      unknown[],
    ]
  >([
    ["subtracts", { expr: "a - b" }, [-1, -2.5, null, 0]],
    ["multiplies by a constant", { expr: "a*2" }, [2, -5, null, 8]],
    [
      "divides, leaving division by zero empty",
      { expr: "a / b" },
      [0.5, null, null, 1],
    ],
    ["takes a remainder", { expr: "a % b" }, [1, null, null, 0]],
    ["raises to a power", { expr: "b ^ 2" }, [4, 0, 1, 16]],
    [
      "reduces a row over the included fields",
      { reduceRow: "max", include: ["b"] },
      [2, 0, 1, 4],
    ],
    [
      "applies a unary function",
      { unary: { fn: "floor", field: "a" } },
      [1, -3, null, 4],
    ],
    ["defaults the unary function to abs", { unary: {} }, [1, 2.5, null, 4]],
    ["numbers the rows", { index: {} }, [0, 1, 2, 3]],
    [
      "places the rows as percentiles",
      { index: { percentile: true } },
      [0, 1 / 3, 2 / 3, 1],
    ],
    ["keeps a running total", { cumulative: { field: "b" } }, [2, 2, 3, 7]],
    [
      "keeps a running mean",
      { cumulative: { fn: "mean", field: "b" } },
      [2, 1, 1, 1.75],
    ],
    [
      "takes a trailing moving mean",
      { window: { field: "b", size: 2 } },
      [2, 1, 0.5, 2.5],
    ],
    [
      "takes a centered moving variance",
      { window: { fn: "variance", field: "b", size: 3, align: "centered" } },
      [1, 2 / 3, 26 / 9, 2.25],
    ],
    [
      "takes a moving standard deviation over a share",
      { window: { fn: "stdDev", field: "b", share: 0.5 } },
      [0, 1, 0.5, 1.5],
    ],
  ])("%s", (_name, options, expected) => {
    const [out] = run(
      { type: "calculateField", alias: "x", ...options },
      values
    )
    const field = out?.fields.find((f) => f.name === "x")
    field?.values.forEach((value, i) =>
      expected[i] === null
        ? expect(value).toBeNull()
        : expect(value).toBeCloseTo(expected[i] as number)
    )
  })

  it("replaces every field but time when asked", () => {
    const out = run(
      { type: "calculateField", alias: "x", expr: "a + 1", replace: true },
      values
    )
    expect(out[0]?.fields.map((f) => f.name)).toEqual(["Time", "x"])
  })

  it("leaves a frame unchanged when the expression names no field", () => {
    expect(
      columns(
        run({ type: "calculateField", alias: "x", expr: "nope + 1" }, values)
      )
    ).toEqual(columns(values))
    expect(
      columns(run({ type: "calculateField", alias: "x" }, values))
    ).toEqual(columns(values))
  })

  it("joins series on time before combining fields of different frames", () => {
    const out = run(
      { type: "calculateField", alias: "sum", expr: "cpu + mem" },
      [
        frame([time([t1, t2]), str("host", ["a", "a"]), num("cpu", [1, 2])]),
        frame([time([t1, t2]), str("host", ["a", "a"]), num("mem", [10, 20])], {
          ref: "B",
        }),
      ]
    )
    expect(out).toHaveLength(1)
    expect(out[0]?.fields.at(-1)?.values).toEqual([11, 22])
  })
})

describe("more value filters and formats", () => {
  const rows = [
    frame([
      str("s", ["1", "x", null, " "]),
      num("n", [1, Number.NaN, 3, null]),
    ]),
  ]

  it.each<
    [Extract<Transform, { type: "filterByValue" }>["filters"][number], number[]]
  >([
    [{ field: "n", op: "gte", value: 3 }, [3]],
    [{ field: "n", op: "lt", value: 3 }, [1]],
    [{ field: "n", op: "lte", value: "3" }, [1, 3]],
    [{ field: "n", op: "eq", value: 1 }, [1]],
    [{ field: "s", op: "eq", value: 1 }, [1]],
    [{ field: "n", op: "neq", value: 1 }, [Number.NaN, 3, null as never]],
    [{ field: "n", op: "null" }, [null as never]],
    [{ field: "s", op: "regex", value: "/X/i" }, [Number.NaN]],
    [{ field: "n", op: "range", from: 2 }, [3]],
    [{ field: "missing", op: "notNull" }, [1, Number.NaN, 3, null as never]],
  ])("filterByValue %j", (filter, kept) => {
    const [out] = run({ type: "filterByValue", filters: [filter] }, rows)
    expect(out?.fields[1]?.values).toEqual(kept)
  })

  it.each([
    ["lower", "Hello World", "hello world"],
    ["sentence", "hello world", "Hello world"],
    ["title", "hello WORLD", "Hello World"],
    ["pascal", "helloWorld again", "HelloWorldAgain"],
    ["camel", "Hello_world again", "helloWorldAgain"],
    ["snake", "helloWorld again", "hello_world_again"],
    ["kebab", "Hello World", "hello-world"],
    ["trim", "  x  ", "x"],
  ] as const)("formatString %s", (format, input, output) => {
    const [out] = run({ type: "formatString", field: "s", format }, [
      frame([str("s", [input, null])]),
    ])
    expect(out?.fields[0]?.values).toEqual([output, null])
  })

  it("formatString leaves other fields and non-text values alone", () => {
    const wire = [frame([num("s", [1])])]
    expect(
      columns(run({ type: "formatString", field: "s", format: "upper" }, wire))
    ).toEqual(columns(wire))
  })

  it.each<
    [
      Extract<Transform, { type: "convertFieldType" }>["conversions"][number],
      unknown[],
    ]
  >([
    [{ field: "v", to: "number" }, [1.5, null, 0, null]],
    [{ field: "v", to: "other" }, ["1.5", "x", "0", null]],
    [{ field: "v", to: "enum" }, ["1.5", "x", "0", null]],
  ])("convertFieldType %j", (conversion, expected) => {
    const [out] = run({ type: "convertFieldType", conversions: [conversion] }, [
      frame([str("v", ["1.5", "x", "0", null])]),
    ])
    expect(out?.fields[0]?.values).toEqual(expected)
  })
})

describe("joins and time series shapes", () => {
  it.each<[string, Transform, WireFrame[], Record<string, unknown[]>[]]>([
    [
      "joinByField without time joins on a shared number field",
      { type: "joinByField" },
      [
        frame([num("id", [2, 1]), str("a", ["x", "y"])]),
        frame([num("id", [1]), str("b", ["z"])], { ref: "B" }),
      ],
      [{ id: [1, 2], a: ["y", "x"], b: ["z", null] }],
    ],
    [
      "joinByField leaves frames without the key unjoined",
      { type: "joinByField", field: "nope" },
      [frame([num("id", [1])])],
      [{ id: [1] }],
    ],
    [
      "prepareTimeSeries long stacks series with label columns",
      { type: "prepareTimeSeries", format: "long" },
      [...twoSeries, frame([str("note", ["x"])], { ref: "C" })],
      [
        {
          Time: [t1, t2, t3, t4, t1, t2, t3, t4],
          instance: ["a", "a", "a", "a", "b", "b", "b", "b"],
          job: ["api", "api", "api", "api", "web", "web", "web", "web"],
          Value: [1, 2, null, 4, 5, 6, 7, 8],
        },
        { note: ["x"] },
      ],
    ],
    [
      "prepareTimeSeries wide joins series on time",
      { type: "prepareTimeSeries", format: "wide" },
      twoSeries,
      [
        {
          Time: [t1, t2, t3, t4],
          '{instance="a", job="api"}': [1, 2, null, 4],
          '{instance="b", job="web"}': [5, 6, 7, 8],
        },
      ],
    ],
    [
      "prepareTimeSeries leaves frames without series alone",
      { type: "prepareTimeSeries", format: "long" },
      [frame([str("note", ["x"])])],
      [{ note: ["x"] }],
    ],
    [
      "merge combines tables on their shared columns",
      { type: "merge" },
      [
        frame([str("host", ["a", "b"]), num("cpu", [1, 2])]),
        frame([str("host", ["a", "c"]), num("mem", [3, 4])], { ref: "B" }),
      ],
      [{ host: ["a", "b", "c"], cpu: [1, 2, null], mem: [3, null, 4] }],
    ],
    [
      "seriesToRows without labels uses the frame names",
      { type: "seriesToRows" },
      [
        series({}, [1], { name: "x" }),
        series({}, [2], { name: "y", ref: "B" }),
      ],
      [{ Time: [t1, t1], Metric: ["x", "y"], Value: [1, 2] }],
    ],
    [
      "sortBy puts empty values last",
      { type: "sortBy", field: "n" },
      [frame([num("n", [null, 2, 1])])],
      [{ n: [1, 2, null] }],
    ],
    [
      "rowsToFields with no mappings reads the first text and number columns",
      { type: "rowsToFields" },
      [
        frame([
          str("name", ["a", "b"]),
          num("value", [1, 2]),
          num("max", [5, 6]),
        ]),
      ],
      [{ a: [1], b: [2] }],
    ],
  ])("%s", (_name, transform, wire, expected) => {
    expect(columns(run(transform, wire))).toEqual(expected)
  })
})
