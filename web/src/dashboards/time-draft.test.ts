import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { readDraft } from "./time-draft"

const backwards = "From must be earlier than To."

describe("readDraft", () => {
  beforeEach(() => {
    vi.useFakeTimers()
    vi.setSystemTime(new Date("2026-12-15T04:00:00.000Z"))
  })

  afterEach(() => {
    vi.useRealTimers()
  })

  it("a range rounded to the day is ordered in the dashboard's zone", () => {
    const read = readDraft(
      "now/d",
      "2026-12-14 12:00:00",
      "America/Los_Angeles"
    )
    expect(read.problem).toBeUndefined()
    expect(read.range?.from).toBe("now/d")
  })

  it("a range that is backwards in the dashboard's zone is refused", () => {
    const read = readDraft("2026-12-16 02:00:00", "now/d", "Asia/Kolkata")
    expect(read.problem).toEqual({ field: "from", message: backwards })
  })

  it("a range in UTC is checked as before", () => {
    expect(readDraft("now/d", "2026-12-15 12:00:00", "UTC").range).toEqual({
      from: "now/d",
      to: String(Date.UTC(2026, 11, 15, 12)),
    })
    expect(readDraft("now/d", "2026-12-14 23:00:00", "UTC").problem).toEqual({
      field: "from",
      message: backwards,
    })
  })
})
