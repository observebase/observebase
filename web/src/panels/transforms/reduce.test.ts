import { describe, expect, it } from "vitest"

import { columns, frame, num, str, t0 } from "@/test/panel-frames"

import type { PreparedFrame } from "./names"
import { reduceFrames } from "./reduce"

describe("reduce", () => {
  it("reduces nothing without frames and copies frames without reducers", () => {
    expect(reduceFrames([], { reducers: ["max"] })).toEqual([])
    const wire = [frame([num("a", [1])])]
    expect(columns(reduceFrames(wire, { reducers: [] }))).toEqual(columns(wire))
  })

  it("adds label columns, empty where a frame lacks the label", () => {
    expect(
      columns(
        reduceFrames(
          [
            frame([num("a", [1, 3])], { labels: { job: "api" } }),
            frame([num("b", [2])]),
          ],
          { reducers: ["max"], labelsToFields: true }
        )
      )
    ).toEqual([
      { Field: ['{job="api"}', "b"], job: ["api", null], Max: [3, 2] },
    ])
  })

  it("reduces each field in place, naming several reductions apart", () => {
    const prepared: PreparedFrame = {
      ref: "A",
      labels: { host: "x", job: "api" },
      fields: [
        { name: "Time", type: "time", values: [t0, t0 + 1000] },
        { name: "v", type: "number", values: [1, 5], seriesName: "cpu" },
        str("host", ["a", null]),
        { name: "flag", type: "bool", values: [true, false] },
      ],
    }
    const [out] = reduceFrames([prepared], {
      reducers: ["max", "count"],
      mode: "reduceFields",
      includeTime: true,
      labelsToFields: true,
    })
    expect(
      out?.fields.map(({ name, type, values, seriesName }) => [
        name,
        type,
        values,
        seriesName,
      ])
    ).toEqual([
      ["Time Max", "time", [t0 + 1000], undefined],
      ["Time Count", "number", [2], undefined],
      ["v Max", "number", [5], "cpu Max"],
      ["v Count", "number", [2], "cpu Count"],
      ["host", "string", ["a"], undefined],
      ["job", "string", ["api"], undefined],
    ])
  })

  it("keeps a field's series name with a single reduction", () => {
    const [out] = reduceFrames(
      [
        {
          ref: "A",
          fields: [
            { name: "v", type: "number", values: [1], seriesName: "cpu" },
          ],
        },
      ],
      { reducers: ["last"], mode: "reduceFields" }
    )
    expect(out?.fields[0]).toMatchObject({ name: "v", seriesName: "cpu" })
  })
})
