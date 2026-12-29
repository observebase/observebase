import { describe, expect, it } from "vitest"

import { stepExploreKind, stepExploreTarget } from "./step-explore"

const read = {
  datasource_uid: "p",
  datasource_name: "Prom",
  text: "up",
  rows: 0,
  series: 1,
  points: 2,
  empty: false,
}

describe("steps", () => {
  it.each([
    ["prometheus", "metrics"],
    ["loki", "logs"],
    ["jaeger", "traces"],
    ["graphite", null],
  ])("explores a %s step as %s", (type, kind) => {
    expect(stepExploreKind(type)).toBe(kind)
  })

  it("links a step's read to its explore page", () => {
    const range = { from: "1", to: "2" }
    expect(
      stepExploreTarget(read, "query_instant", "prometheus", range)
    ).toMatchObject({
      params: { datasourceUid: "p" },
      search: { q: "up", from: "1", to: "2", mode: "table" },
    })
    expect(
      stepExploreTarget({ ...read, text: '{app="a"}' }, "query_range", "loki", {
        from: null,
        to: null,
      })?.search
    ).toEqual({ q: '{app="a"}' })
    expect(
      stepExploreTarget(
        { ...read, text: "rate($metric[5m])" },
        "query_range",
        "prometheus",
        range
      )
    ).toBeNull()
    expect(
      stepExploreTarget(
        { ...read, text: " " },
        "query_range",
        "prometheus",
        range
      )
    ).toBeNull()
    expect(stepExploreTarget(read, "query_range", undefined, range)).toBeNull()
    expect(stepExploreTarget(read, "query_range", "graphite", range)).toBeNull()
  })
})
