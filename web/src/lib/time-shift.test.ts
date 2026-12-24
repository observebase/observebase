import { describe, expect, it } from "vitest"

import { shift, zoomOut } from "./time-shift"

const now = Date.UTC(2026, 0, 5, 12, 0, 0)
const iso = (ms: number) => new Date(ms).toISOString()
const hour = 3_600_000

describe("zoomOut", () => {
  it("doubles a past range around its center", () => {
    expect(zoomOut(iso(now - 4 * hour), iso(now - 2 * hour), now)).toEqual({
      from: iso(now - 5 * hour),
      to: iso(now - hour),
    })
  })

  it("keeps a range that would pass now ending at now", () => {
    expect(zoomOut("now-1h", "now", now)).toEqual({
      from: iso(now - 2 * hour),
      to: iso(now),
    })
  })

  it("refuses a range it cannot read or that runs backwards", () => {
    expect(zoomOut("later", "now", now)).toBeNull()
    expect(zoomOut("now", "now-1h", now)).toBeNull()
  })
})

describe("shift", () => {
  it.each([
    [-1, { from: iso(now - 3 * hour), to: iso(now - hour) }],
    [1, { from: iso(now - 2 * hour), to: iso(now) }],
  ] as const)(
    "moves a range half its length in direction %i",
    (direction, range) => {
      expect(shift(iso(now - 2 * hour), iso(now), now, direction)).toEqual(
        range
      )
    }
  )

  it("refuses a range it cannot read", () => {
    expect(shift("x", "now", now, 1)).toBeNull()
  })
})
