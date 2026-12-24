import { describe, expect, it } from "vitest"

import type { WireFrame } from "@/dashboards/queries"
import { columns, frame, num, str } from "@/test/panel-frames"

import { joinByField, type JoinOptions } from "./join"

function join(wire: WireFrame[], options: JoinOptions = {}) {
  return columns(joinByField(wire, options))
}

describe("join by field", () => {
  it("sorts a single frame by its key, empty keys last", () => {
    expect(
      join(
        [frame([num("k", [3, null, 1, null]), str("v", ["c", "x", "a", "y"])])],
        {
          field: "k",
        }
      )
    ).toEqual([{ k: [1, 3, null, null], v: ["a", "c", "x", "y"] }])
  })

  it("keeps a single frame's row order in a tabular join", () => {
    expect(
      join([frame([str("v", ["b", "a"]), num("k", [2, 1])])], {
        field: "k",
        mode: "outerTabular",
      })
    ).toEqual([{ k: [2, 1], v: ["b", "a"] }])
  })

  it("joins nothing when frames share no number field and have no time", () => {
    const wire = [frame([num("a", [1])]), frame([num("b", [2])])]
    expect(join(wire)).toEqual(columns(wire))
    expect(join([frame([str("s", ["x"])])])).toEqual([{ s: ["x"] }])
  })

  it("keeps rows with an empty key after the joined ones in an outer join", () => {
    expect(
      join(
        [
          frame([num("k", [1, null]), num("a", [10, 11])]),
          frame([num("k", [1]), num("b", [20])]),
        ],
        { field: "k" }
      )
    ).toEqual([{ k: [1, null], a: [10, 11], b: [20, null] }])
  })

  it("leaves rows with an empty key unmatched in a tabular join", () => {
    expect(
      join(
        [
          frame([num("k", [null, 1]), num("a", [10, 11])]),
          frame([num("k", [1, null]), num("b", [20, 21])]),
        ],
        { field: "k", mode: "outerTabular" }
      )
    ).toEqual([{ k: [null, 1, null], a: [10, 11, null], b: [null, 20, 21] }])
  })
})
