import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { dataPanel, frame, num, str } from "@/test/panel-frames"
import { panelData } from "@/test/panel-render"

import {
  clockRange,
  compareClaims,
  dayWord,
  figureParts,
  foldsIntoNewer,
  movedCountText,
  newerVersion,
  newestWindowFirst,
  niceCeiling,
  overlayPoints,
  sameWindowDayBefore,
  sharedRead,
  versionLabel,
} from "./versions"

type Claim = ReturnType<typeof componentSchemas.FindingClaim.parse>

const now = new Date("2026-12-01T12:00:00Z")

function claim(
  text: string,
  figures: [string, number, string | null, string | null][] = []
): Claim {
  return {
    text,
    inferred: false,
    evidence: [],
    figures: figures.map(([figure, value, unit, quantity]) => ({
      text: figure,
      value,
      unit,
      quantity,
    })),
  }
}

describe("versions", () => {
  it.each([
    ["2026-12-01T08:00:00Z", "Today", "08:00 today"],
    ["2026-11-30T08:00:00Z", "Yesterday", "08:00 yesterday"],
    ["2026-11-20T08:00:00Z", "20 Nov", "20 Nov 08:00"],
  ])("labels a version ending %s", (to, day, label) => {
    expect(dayWord(to, now, "UTC")).toBe(day)
    expect(
      versionLabel(
        { from: null, to, as_of: null, created_at: "2026-12-01T00:00:00Z" },
        now,
        "UTC"
      )
    ).toBe(label)
  })

  it("orders versions by window end then creation, and words their windows", () => {
    const versions = [
      {
        id: "a",
        from: null,
        to: null,
        as_of: null,
        created_at: "2026-12-01T09:00:00Z",
      },
      {
        id: "b",
        from: null,
        to: "2026-12-01T10:00:00Z",
        as_of: null,
        created_at: "2026-12-01T08:00:00Z",
      },
      {
        id: "c",
        from: null,
        to: "2026-12-01T10:00:00Z",
        as_of: null,
        created_at: "2026-12-01T08:30:00Z",
      },
    ]
    expect(newestWindowFirst(versions).map((version) => version.id)).toEqual([
      "c",
      "b",
      "a",
    ])
    expect(
      clockRange("2026-12-01T09:00:00Z", "2026-12-01T10:00:00Z", "UTC")
    ).toBe("09:00 to 10:00 UTC")
    expect(
      clockRange("2026-11-30T23:00:00Z", "2026-12-01T01:00:00Z", "UTC")
    ).toBe("30 Nov 23:00 to 01:00 UTC")
  })

  it("pairs claims across versions by quantity, then by text", () => {
    const left = [
      claim("Errors at 12%", [["12%", 12, "%", "error rate"]]),
      claim("Pool is full"),
      claim("Latency 300 ms", [["300 ms", 300, "ms", null]]),
      claim("Gone claim"),
    ]
    const right = [
      claim("New finding"),
      claim("Error rate 13%", [["13%", 13, "%", "Error  Rate"]]),
      claim("pool is   FULL"),
      claim("Latency 500 ms", [["500 ms", 500, "ms", null]]),
    ]
    const rows = compareClaims(left, right)
    expect(
      rows.map((row) => [
        row.left?.text ?? null,
        row.right?.text ?? null,
        row.moved,
      ])
    ).toEqual([
      [null, "New finding", false],
      ["Errors at 12%", "Error rate 13%", false],
      ["Pool is full", "pool is   FULL", false],
      [null, "Latency 500 ms", false],
      ["Latency 300 ms", null, false],
      ["Gone claim", null, false],
    ])
    expect(
      compareClaims(
        [claim("x", [["1 s", 1, "s", "p95"]])],
        [claim("y", [["2 ms", 2, "ms", "p95"]])]
      )[0]?.moved
    ).toBe(true)
    expect(
      compareClaims(
        [claim("same", [["1", 1, null, null]])],
        [
          claim("same", [
            ["1", 1, null, null],
            ["2", 2, null, null],
          ]),
        ]
      )[0]?.moved
    ).toBe(true)
    expect(
      compareClaims(
        [claim("same", [["10", 10, null, null]])],
        [claim("same", [["11", 11, null, null]])]
      )[0]?.moved
    ).toBe(false)
    expect(
      compareClaims(
        [claim("same", [["10", 10, null, null]])],
        [claim("same", [["20", 20, null, null]])]
      )[0]?.moved
    ).toBe(true)
  })

  it.each([
    [[], "No claim's numbers moved."],
    [[{ left: null, right: null, moved: true }], "1 claim's numbers moved."],
    [
      [
        { left: null, right: null, moved: true },
        { left: null, right: null, moved: true },
      ],
      "2 claims' numbers moved.",
    ],
  ])("counts moved claims (%#)", (rows, text) => {
    expect(movedCountText(rows)).toBe(text)
  })

  it("splits text around its figures", () => {
    expect(
      figureParts("p95 at 840 ms, up 3x", [
        { text: "840 ms" },
        { text: "" },
        { text: "missing" },
        { text: "3x" },
      ])
    ).toEqual([
      { text: "p95 at ", figure: false },
      { text: "840 ms", figure: true },
      { text: ", up ", figure: false },
      { text: "3x", figure: true },
    ])
  })

  it("finds the same single timeseries read in both versions", () => {
    const left = [
      dataPanel("stat"),
      dataPanel("timeseries", {
        id: "l",
        queries: [{ query: "a" }, { query: "b" }],
      }),
      dataPanel("timeseries", { id: "l2", queries: [{ query: "Rate(x)" }] }),
    ]
    const right = [
      dataPanel("timeseries", {
        id: "r",
        queries: [{ query: " rate(X) ", datasource: "ds" }],
      }),
    ]
    expect(sharedRead(left, right)).toEqual({ left: left[2], right: right[0] })
    expect(sharedRead(left, [])).toBeNull()
  })

  it("lays a single series over the window's start", () => {
    const from = "2026-12-01T10:00:00Z"
    const start = Date.parse(from)
    expect(
      overlayPoints(
        panelData(
          [
            frame([
              {
                name: "Time",
                type: "time",
                values: [start + 1000, start + 2000],
              },
              num("v", [1, null]),
            ]),
          ],
          { from }
        )
      )
    ).toEqual([{ offset: 1000, value: 1 }])
    expect(overlayPoints(panelData([], { from }))).toBeNull()
    expect(
      overlayPoints(panelData([frame([str("s", ["a"])])], { from }))
    ).toBeNull()
    expect(
      overlayPoints(
        panelData(
          [frame([{ name: "Time", type: "time", values: [1] }, num("v", [1])])],
          { from: "now-1h" }
        )
      )
    ).toBeNull()
    expect(
      overlayPoints(
        panelData(
          [
            frame([
              { name: "Time", type: "time", values: ["x"] },
              num("v", [1]),
            ]),
          ],
          { from }
        )
      )
    ).toBeNull()
  })

  it.each([
    [0, 1],
    [-3, 1],
    [7, 10],
    [180, 200],
    [240, 250],
    [0.04, 0.05],
  ])("rounds %d up to a nice axis top", (value, top) => {
    expect(niceCeiling(value)).toBeCloseTo(top)
  })

  it("moves a window back a day and follows newer versions", () => {
    expect(
      sameWindowDayBefore({
        from: "1970-01-02T00:00:00Z",
        to: "1970-01-03T00:00:00Z",
      })
    ).toEqual({ from: "0", to: "86400000" })
    expect(sameWindowDayBefore({ from: null, to: "x" })).toBeNull()
    expect(sameWindowDayBefore({ from: "x", to: "y" })).toBeNull()
    const versions = [
      { id: "a", state: "succeeded" as const },
      { id: "b", state: "running" as const },
    ]
    expect(newerVersion("a", versions)).toEqual(versions[1])
    expect(newerVersion("b", versions)).toBeNull()
    expect(newerVersion("z", versions)).toBeNull()
    expect(newerVersion("a", undefined)).toBeNull()
    expect([foldsIntoNewer("running"), foldsIntoNewer("succeeded")]).toEqual([
      false,
      true,
    ])
  })
})
