import { describe, expect, it } from "vitest"

import { otherZone, shownTime, shownTimeSpan, shownZone } from "./shown-time"

const at = "2026-12-08T15:20:00Z"
const later = "2026-12-08T15:50:30Z"
const nextDay = "2026-12-09T01:00:00Z"

describe("shownTime", () => {
  it("writes the instant on the clock of the zone it is given", () => {
    expect(shownTime(at, "UTC")).toBe("2026-12-08 15:20")
    expect(shownTime(at, "Asia/Kolkata")).toBe("2026-12-08 20:50")
    expect(shownTime(at, "Asia/Kolkata", "short")).toBe("8 Dec 20:50")
    expect(shownTime(at, "Asia/Kolkata", "clock")).toBe("20:50")
  })

  it("moves to the next day when the zone is ahead", () => {
    expect(shownTime("2026-12-08T21:00:00Z", "Asia/Kolkata", "short")).toBe(
      "9 Dec 02:30"
    )
  })

  it("shows seconds only when there are some", () => {
    expect(shownTime(later, "UTC", "clock")).toBe("15:50:30")
  })

  it("takes epoch milliseconds", () => {
    expect(shownTime(Date.parse(at), "UTC")).toBe("2026-12-08 15:20")
  })
})

describe("shownTimeSpan", () => {
  it("drops the day from the end of a span inside one day", () => {
    expect(shownTimeSpan(at, later, "UTC", "short")).toBe(
      "8 Dec 15:20 to 15:50:30"
    )
  })

  it("keeps the day when the span crosses midnight in that zone", () => {
    expect(shownTimeSpan(at, nextDay, "UTC", "short")).toBe(
      "8 Dec 15:20 to 9 Dec 01:00"
    )
    expect(shownTimeSpan(at, nextDay, "Asia/Kolkata", "short")).toBe(
      "8 Dec 20:50 to 9 Dec 06:30"
    )
  })
})

describe("shownZone", () => {
  it("names a zone only when it is not the browser's", () => {
    expect(shownZone(undefined)).toBe("")
    expect(shownZone("UTC")).toBe(" UTC")
    expect(shownZone("Asia/Kolkata")).toBe(" Asia/Kolkata")
  })
})

describe("otherZone", () => {
  it("keeps a zone only when it is not the browser's", () => {
    expect(otherZone(undefined)).toBeUndefined()
    expect(otherZone("UTC")).toBeUndefined()
    expect(otherZone("Asia/Kolkata")).toBe("Asia/Kolkata")
  })
})
