import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { traceUrlTemplate } from "@/lib/links"
import { createFieldResolver } from "@/panels/field-config"
import type { PreparedFrame } from "@/panels/transforms"
import type { DataPanel } from "@/spec"
import { fixture } from "@/test/api-fixtures"

import { traceColumnOverrides } from "./trace-columns"

function source(uid: string, type: string) {
  return fixture(componentSchemas.DatasourceStatus, { uid, type, name: uid })
}

const all = [
  source("loki", "loki"),
  source("tempo", "tempo"),
  source("ch", "clickhouse"),
  source("prom", "prometheus"),
]

function table(
  datasource: string,
  extra: Partial<DataPanel> = {},
  queries: DataPanel["queries"] = [{ query: "q" }]
): DataPanel {
  return {
    id: "p1",
    type: "table",
    title: "Spans",
    gridPos: { x: 0, y: 0, w: 12, h: 8 },
    datasource,
    queries,
    ...extra,
  }
}

function frame(ref: string, names: [string, "string" | "number"][]) {
  return {
    ref,
    fields: names.map(([name, type]) => ({ name, type, values: [] })),
  } as unknown as PreparedFrame
}

function overrides(panel: DataPanel, frames: PreparedFrame[]) {
  return traceColumnOverrides(
    panel,
    frames,
    all,
    createFieldResolver(panel, {})
  )
}

describe("trace column overrides", () => {
  it("links trace ids and reads durations in nanoseconds from a trace store", () => {
    const panel = table("tempo")
    expect(
      overrides(panel, [
        frame("A", [
          ["trace_id", "string"],
          ["Duration", "number"],
          ["name", "string"],
        ]),
      ])
    ).toEqual([
      {
        match: { field: "trace_id" },
        links: [{ title: "Open trace", url: traceUrlTemplate("tempo") }],
      },
      { match: { field: "Duration" }, unit: "ns" },
    ])
  })

  it("links a logs table to the trace store beside it and leaves its durations alone", () => {
    expect(
      overrides(table("loki"), [
        frame("A", [
          ["traceID", "string"],
          ["Duration", "number"],
        ]),
      ])
    ).toEqual([
      {
        match: { field: "traceID" },
        links: [{ title: "Open trace", url: traceUrlTemplate("tempo") }],
      },
    ])
  })

  it("keeps a column the frames disagree about", () => {
    const panel = table("tempo", {}, [
      { ref: "A", query: "a" },
      { ref: "B", query: "b", datasource: "ch" },
    ])
    expect(
      overrides(panel, [
        frame("A", [["traceId", "string"]]),
        frame("B", [["traceId", "string"]]),
      ])
    ).toEqual([])
  })

  it("takes the one datasource when a frame names no query", () => {
    expect(
      overrides(table("ch"), [frame("Z", [["Duration", "number"]])])
    ).toEqual([{ match: { field: "Duration" }, unit: "ns" }])
  })

  it("respects a unit or link the panel already sets", () => {
    const panel = table("tempo", {
      unit: "ms",
      links: [{ title: "mine", url: "https://example.test" }],
    })
    expect(
      overrides(panel, [
        frame("A", [
          ["trace_id", "string"],
          ["Duration", "number"],
        ]),
      ])
    ).toEqual([])
  })

  it("changes nothing outside a table", () => {
    expect(
      overrides(table("tempo", { type: "timeseries" }), [
        frame("A", [["trace_id", "string"]]),
      ])
    ).toEqual([])
  })
})
