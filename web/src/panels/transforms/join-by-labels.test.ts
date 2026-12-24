import { describe, expect, it } from "vitest"

import { columns, frame, num, str, t0 } from "@/test/panel-frames"

import { joinByLabels } from "./join-by-labels"

describe("join by labels", () => {
  it("leaves frames as they are when none has the value label", () => {
    const wire = [frame([num("v", [1])], { labels: { job: "api" } })]
    expect(
      columns(joinByLabels(wire, { type: "joinByLabels", value: "metric" }))
    ).toEqual(columns(wire))
  })

  it("joins on every other label, rows without a time last", () => {
    const out = joinByLabels(
      [
        frame(
          [
            { name: "Time", type: "time", values: [t0 + 1000, null, t0] },
            num("v", [1, 2, 3]),
          ],
          { labels: { metric: "cpu", host: "a" } }
        ),
        frame([{ name: "Time", type: "time", values: [t0] }, num("v", [9])], {
          labels: { metric: "mem", host: "a", zone: "z" },
        }),
        frame([str("note", ["x"])], { labels: { metric: "skip" } }),
      ],
      { type: "joinByLabels", value: "metric" }
    )
    expect(columns(out)).toEqual([
      {
        Time: [t0, t0, t0 + 1000, null],
        host: ["a", "a", "a", "a"],
        zone: ["", "z", "", ""],
        cpu: [3, null, 1, 2],
        mem: [null, 9, null, null],
      },
      { note: ["x"] },
    ])
  })

  it("names columns by value and field when a frame has several numbers", () => {
    const out = joinByLabels(
      [frame([num("a", [1]), num("b", [2])], { labels: { metric: "cpu" } })],
      { type: "joinByLabels", value: "metric", on: [] }
    )
    expect(columns(out)).toEqual([{ "cpu a": [1], "cpu b": [2] }])
  })
})
