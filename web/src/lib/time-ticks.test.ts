import { describe, expect, it } from "vitest"

import { timeLabel, timeTicks } from "./time-ticks"

const minute = 60_000
const start = Date.UTC(2026, 0, 5, 10, 0)

describe("timeLabel", () => {
  it.each([
    [2 * minute, "10:00:00"],
    [60 * minute, "10:00"],
    [2 * 86_400_000, "01-05 10:00"],
    [10 * 86_400_000, "01-05"],
  ])("labels a tick over a %i ms span", (span, label) => {
    expect(timeLabel(start, span, "UTC")).toBe(label)
  })
})

describe("timeTicks", () => {
  it("puts ticks where values cross a nice interval", () => {
    const xs = Array.from({ length: 61 }, (_, i) => start + i * minute)
    expect(timeTicks(xs, 4, "UTC")).toEqual([
      { index: 0, label: "10:00" },
      { index: 15, label: "10:15" },
      { index: 30, label: "10:30" },
      { index: 45, label: "10:45" },
      { index: 60, label: "11:00" },
    ])
  })

  it("follows the zone's wall clock", () => {
    const xs = Array.from({ length: 5 }, (_, i) => start + i * 30 * minute)
    expect(timeTicks(xs, 2, "Asia/Kolkata")).toEqual([
      { index: 1, label: "16:00" },
      { index: 3, label: "17:00" },
    ])
  })

  it("uses the browser's offset without a zone", () => {
    const xs = [start, start + 30 * minute, start + 60 * minute]
    expect(timeTicks(xs, 10, undefined).length).toBeGreaterThan(0)
  })

  it("has no ticks without values or room", () => {
    expect(timeTicks([], 5, "UTC")).toEqual([])
    expect(timeTicks([start], 0, "UTC")).toEqual([])
  })
})
