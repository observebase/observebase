import { describe, expect, it } from "vitest"

import type { WireFrame } from "@/dashboards/queries"

import { keysOf, mergeTail, emptyTail, newestTime, rowTime } from "./frames"

function logFrame(
  fields: WireFrame["fields"],
  labels?: Record<string, string>
): WireFrame {
  return labels === undefined
    ? { ref: "A", fields }
    : { ref: "A", fields, labels }
}

describe("log frame keys", () => {
  it("keys a line by its labels in name order, its time and its message", () => {
    const fields: WireFrame["fields"] = [
      { name: "Time", type: "time", values: [1] },
      { name: "msg", type: "string", values: ["hi"] },
      { name: "extra", type: "string", values: ["x"] },
    ]
    expect([
      ...keysOf([logFrame(fields, { b: "2", a: "1", c: "3", d: "0" })]),
    ]).toEqual([
      JSON.stringify([
        [
          ["a", "1"],
          ["b", "2"],
          ["c", "3"],
          ["d", "0"],
        ],
        1,
        "hi",
      ]),
    ])
  })

  it("prefers the nanosecond time and keys by every field without a message", () => {
    expect([
      ...keysOf([
        logFrame([
          { name: "Time", type: "time", values: [1] },
          { name: "TimeNs", type: "string", values: ["1000001"] },
          { name: "Line", type: "string", values: ["a"] },
        ]),
      ]),
    ]).toEqual([JSON.stringify([[], "1000001", "a"])])
    expect([
      ...keysOf([
        logFrame([
          { name: "TimeNs", type: "string", values: ["7"] },
          { name: "service", type: "string", values: ["api"] },
        ]),
      ]),
    ]).toEqual([JSON.stringify([[], "7", "api"])])
    expect([
      ...keysOf([logFrame([{ name: "count", type: "number", values: [3] }])]),
    ]).toEqual([JSON.stringify([[], 3])])
  })

  it("reads no time from a row without a numeric time", () => {
    const frame = logFrame([
      { name: "Time", type: "time", values: ["soon"] },
      { name: "Line", type: "string", values: ["a"] },
    ])
    expect(rowTime(frame, 0)).toBeNull()
    expect(rowTime(logFrame([]), 0)).toBeNull()
    expect(newestTime([frame])).toBeNull()
  })

  it("drops lines without a time first when the buffer is full", () => {
    const merged = mergeTail(
      emptyTail,
      [
        logFrame([
          { name: "Time", type: "time", values: [5, null, 6] },
          { name: "Line", type: "string", values: ["a", "b", "c"] },
        ]),
      ],
      2
    )
    expect(merged.frames[0]?.fields[1]?.values).toEqual(["a", "c"])
    expect(merged.newest).toBe(6)
  })

  it("keeps only the newest lines past the cap", () => {
    const merged = mergeTail(
      emptyTail,
      [
        logFrame([
          { name: "Time", type: "time", values: [3, 1, 2] },
          { name: "Line", type: "string", values: ["c", "a", "b"] },
        ]),
      ],
      1
    )
    expect(merged.frames[0]?.fields[1]?.values).toEqual(["c"])
  })

  it("keeps the last newest time once no line is left", () => {
    expect(mergeTail({ ...emptyTail, newest: 9 }, [], 1000, 100).newest).toBe(9)
  })
})
