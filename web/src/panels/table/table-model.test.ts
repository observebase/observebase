import { describe, expect, it } from "vitest"

import type { WireFrame } from "@/dashboards/queries"
import type { DataPanel } from "@/spec"
import {
  dataPanel,
  frame,
  num,
  other,
  str,
  t0,
  time,
} from "@/test/panel-frames"

import { createFieldResolver } from "../field-config"
import { must } from "../must"
import { prepareFrames } from "../transforms"
import {
  cellOf,
  cellTooltipAt,
  selectFrames,
  tableModel,
  type TableModel,
} from "./table-model"

function build(wire: WireFrame[], extra: Partial<DataPanel> = {}) {
  const panel = dataPanel("table", extra)
  const fields = createFieldResolver(panel)
  const model: TableModel = tableModel(
    prepareFrames(panel, wire),
    fields,
    "UTC"
  )
  return { model, fields }
}

function column(model: TableModel, label: string) {
  return must(model.columns.find((c) => c.label === label))
}

describe("table model", () => {
  it("keys repeated field names apart and fills missing cells", () => {
    const { model } = build([
      frame([num("v", [1, 2]), num("v", [3]), str("s", ["a", "b"])]),
    ])
    expect(model.columns.map((c) => c.key)).toEqual([
      "field:v",
      "field:v#1",
      "field:s",
    ])
    expect(model.rows.map((r) => r.values["field:v#1"])).toEqual([3, null])
  })

  it("adds a query column when frames come from several queries", () => {
    const { model } = build([
      frame([num("v", [1])], { ref: "A" }),
      frame([num("w", [2])], { ref: "B" }),
    ])
    expect(model.columns.map((c) => c.label)).toEqual(["Query", "v", "w"])
    expect(
      model.rows.map((r) => [r.values["query:ref"], r.values["field:w"]])
    ).toEqual([
      ["A", null],
      ["B", 2],
    ])
  })

  it("makes one row per labelled series with its last value", () => {
    const { model } = build([
      frame(
        [time([t0, t0 + 1]), num("Value", [1, null]), str("note", ["x", null])],
        {
          labels: { job: "api", az: "1" },
        }
      ),
      frame([time([t0]), num("Value", [5]), other("raw", [undefined])], {
        labels: { job: "web" },
      }),
    ])
    expect(model.columns.map((c) => c.key)).toEqual([
      "label:az",
      "label:job",
      "field:Value",
      "field:note",
      "field:raw",
    ])
    expect(model.rows.map((r) => Object.values(r.values))).toEqual([
      ["1", "api", 1, "x", null],
      [null, "web", 5, null, null],
    ])
  })

  it("heads a column by its field name when frames name it differently", () => {
    const { model } = build(
      [
        frame([num("v", [1])], { ref: "A" }),
        frame([num("v", [2])], { ref: "B" }),
      ],
      {
        overrides: [{ match: { query: "A" }, displayName: "First" }],
      }
    )
    expect(model.columns.map((c) => c.label)).toEqual(["Query", "v"])
  })
})

describe("frame choice", () => {
  const frames = prepareFrames(dataPanel("table"), [
    frame([num("a", [1])]),
    frame([num("b", [1])]),
  ])

  it.each<[unknown, string[]]>([
    [undefined, ["a", "b"]],
    [1, ["b"]],
    [9, ["b"]],
    [-3, ["a"]],
  ])("picks frame %j", (index, names) => {
    expect(selectFrames(frames, index).map((f) => f.fields[0]?.name)).toEqual(
      names
    )
  })

  it("keeps a single frame", () => {
    const one = frames.slice(0, 1)
    expect(selectFrames(one, 0)).toBe(one)
  })
})

describe("cells", () => {
  it("writes times in the zone and objects as JSON", () => {
    const { model, fields } = build([
      frame([time([t0], "at"), other("obj", [{ a: 1 }])]),
    ])
    const row = must(model.rows[0])
    expect(cellOf(fields, column(model, "at"), row).text).toBe(
      "2026-11-21 10:00:00"
    )
    expect(cellOf(fields, column(model, "obj"), row).text).toBe('{"a":1}')
  })

  it("colors a value by its threshold level and word", () => {
    const { model, fields } = build([frame([num("v", [1, 90])])], {
      thresholds: [{ color: "ok" }, { value: 80, color: "critical" }],
    })
    const [low, high] = model.rows
    expect(cellOf(fields, column(model, "v"), must(low))).toMatchObject({
      level: "ok",
      word: "OK",
    })
    expect(cellOf(fields, column(model, "v"), must(high))).toEqual({
      text: "90",
      color: "var(--threshold-critical)",
      level: "critical",
      word: "Critical",
    })
  })

  it("colors a scheme value at the base level without a word", () => {
    const { model, fields } = build([frame([num("v", [1, 9])])], {
      colorMode: "scheme",
      colorScheme: "blues",
    })
    expect(
      cellOf(fields, column(model, "v"), must(model.rows[1]))
    ).toMatchObject({
      level: "base",
      word: "",
    })
  })

  it("leaves a value with no threshold plain", () => {
    const { model, fields } = build([frame([num("v", [1])])])
    expect(cellOf(fields, column(model, "v"), must(model.rows[0]))).toEqual({
      text: "1",
      color: null,
      level: null,
      word: "",
    })
  })

  it.each<[string, WireFrame, string | null]>([
    [
      "shows a number field's value",
      frame([num("v", [1]), num("tip", [2.5])]),
      "2.5",
    ],
    [
      "shows a time field in the zone",
      frame([num("v", [1]), time([t0], "tip")]),
      "2026-11-21 10:00:00",
    ],
    [
      "shows an object field as JSON",
      frame([num("v", [1]), other("tip", [[1, 2]])]),
      "[1,2]",
    ],
    [
      "shows nothing for an empty field",
      frame([num("v", [1]), num("tip", [null])]),
      null,
    ],
    ["shows nothing for a missing field", frame([num("v", [1])]), null],
  ])("a cell tooltip %s", (_, wire, text) => {
    const { model, fields } = build([wire], {
      overrides: [
        { match: { field: "v" }, tooltipField: "tip", tooltipPlacement: "top" },
      ],
    })
    const tip = cellTooltipAt(fields, column(model, "v"), must(model.rows[0]))
    expect(tip).toEqual(text === null ? null : { text, placement: "top" })
  })

  it("finds a tooltip field by its display name", () => {
    const { model, fields } = build([frame([num("v", [1]), num("raw", [7])])], {
      overrides: [
        { match: { field: "v" }, tooltipField: "Pretty" },
        { match: { field: "raw" }, displayName: "Pretty" },
      ],
    })
    expect(
      cellTooltipAt(fields, column(model, "v"), must(model.rows[0]))?.text
    ).toBe("7")
  })

  it("has no tooltip without a tooltip field", () => {
    const { model, fields } = build([frame([num("v", [1])])])
    expect(
      cellTooltipAt(fields, column(model, "v"), must(model.rows[0]))
    ).toBeNull()
  })
})
