import { describe, expect, it } from "vitest"

import { anchorTime } from "./anchor-time"

const noon = Date.parse("2026-12-12T12:00:00Z")

describe("anchorTime", () => {
  it("shows only the time for a spot from today", () => {
    expect(anchorTime("2026-12-12T09:05:00Z", "UTC", noon)).toBe("09:05")
  })

  it("adds the date for a spot from another day", () => {
    expect(anchorTime("2026-12-01T13:43:00Z", "UTC", noon)).toBe(
      "2026-12-01 13:43"
    )
  })

  it("reads the time and the day in the given zone", () => {
    expect(anchorTime("2026-12-12T22:30:00Z", "Asia/Kolkata", noon)).toBe(
      "2026-12-13 04:00"
    )
    const spot = "2026-12-12T22:30:00Z"
    const afterMidnight = noon + 7 * 3600e3
    expect(anchorTime(spot, "Asia/Kolkata", afterMidnight)).toBe("04:00")
  })

  it("shows nothing for a time it cannot read", () => {
    expect(anchorTime("later", "UTC", noon)).toBe("")
  })
})
