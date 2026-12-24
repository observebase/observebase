import { describe, expect, it } from "vitest"

import {
  dayLabel,
  dayText,
  monthTitle,
  monthWeeks,
  pickDay,
  selectedSpan,
  shiftMonth,
  weekdayLetters,
} from "./calendar"

describe("calendar", () => {
  it("writes and labels a day", () => {
    const day = { year: 2026, month: 0, day: 5 }
    expect(dayText(day)).toBe("2026-01-05")
    expect(dayLabel(day)).toBe("5 January 2026")
    expect(monthTitle(2026, 11)).toBe("December 2026")
  })

  it.each([
    [2026, 0, -1, { year: 2025, month: 11 }],
    [2026, 11, 1, { year: 2027, month: 0 }],
    [2026, 5, 14, { year: 2027, month: 7 }],
  ])("shifts %i-%i by %i months", (year, month, by, shifted) => {
    expect(shiftMonth(year, month, by)).toEqual(shifted)
  })

  it("lays a month out in weeks from Monday", () => {
    const weeks = monthWeeks(2026, 1)
    expect(weekdayLetters).toHaveLength(7)
    expect(weeks).toHaveLength(5)
    expect(weeks[0]?.[0]).toEqual({ year: 2026, month: 0, day: 26 })
    expect(weeks[0]?.[6]).toEqual({ year: 2026, month: 1, day: 1 })
    expect(weeks[4]?.[6]).toEqual({ year: 2026, month: 2, day: 1 })
    const february2027 = monthWeeks(2027, 1)
    expect(february2027).toHaveLength(4)
    expect(february2027[0]?.[0]).toEqual({ year: 2027, month: 1, day: 1 })
  })

  it("picks a range of days in either order", () => {
    const first = pickDay(null, "2026-01-10")
    expect(first).toEqual({ start: "2026-01-10", end: null })
    expect(pickDay(first, "2026-01-12")).toEqual({
      start: "2026-01-10",
      end: "2026-01-12",
    })
    expect(pickDay(first, "2026-01-02")).toEqual({
      start: "2026-01-02",
      end: "2026-01-10",
    })
    expect(
      pickDay({ start: "2026-01-02", end: "2026-01-10" }, "2026-02-01")
    ).toEqual({ start: "2026-02-01", end: null })
  })

  it("spans a selection from its first to its last day", () => {
    expect(selectedSpan(null)).toBeNull()
    expect(selectedSpan({ start: "a", end: null })).toEqual({
      first: "a",
      last: "a",
    })
    expect(selectedSpan({ start: "a", end: "b" })).toEqual({
      first: "a",
      last: "b",
    })
  })
})
