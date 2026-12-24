import { describe, expect, it } from "vitest"

import { withDayBreaks, withoutLoneToday } from "./day-label"

const now = new Date(2026, 11, 16, 12).getTime()

function entry(key: string, day: number) {
  return { key, at: new Date(2026, 11, day, 9).toISOString() }
}

function labels(days: number[]) {
  return withoutLoneToday(
    withDayBreaks(
      days.map((day) => entry(String(day), day)),
      now
    )
  ).flatMap((row) => (row.kind === "day" ? [row.label] : []))
}

describe("withoutLoneToday", () => {
  it("leaves out Today when every entry is from today", () => {
    expect(labels([16, 16])).toEqual([])
  })

  it("keeps a single older day, and Today after an older one", () => {
    expect(labels([15])).toEqual(["Yesterday"])
    expect(labels([15, 16])).toEqual(["Yesterday", "Today"])
  })
})
