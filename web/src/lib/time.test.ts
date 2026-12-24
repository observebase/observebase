import { afterEach, describe, expect, it, vi } from "vitest"

import {
  namedZone,
  browserZoneName,
  describeDuration,
  describeInstant,
  describeRange,
  displayZone,
  exploreRange,
  formatDateTime,
  formatDateTimeMs,
  formatShortRelative,
  isAbsoluteOrdered,
  isRangeTooLong,
  isSubMinuteOffset,
  isTimeValue,
  isZoneChoice,
  parseUserTime,
  rangePhrase,
  readTimeInput,
  refreshToMs,
  relativeTickMs,
  requestZone,
  resolveTime,
  timeFormatHint,
  timeOptionsFor,
  zoneChoiceLabel,
  zoneChoices,
  zonedDateTime,
  zonedDateTimeMs,
  zonedTimeValue,
  zoneOffsetMs,
} from "./time"

const now = Date.UTC(2026, 5, 17, 14, 30, 45, 500)
const iso = (ms: number) => new Date(ms).toISOString()
const browser = Intl.DateTimeFormat().resolvedOptions().timeZone

afterEach(() => {
  vi.useRealTimers()
})

describe("isTimeValue", () => {
  it.each([
    ["now", true],
    ["now-6h", true],
    ["now/d", true],
    ["now-1d/d", true],
    ["now-0h", false],
    ["2026-01-02T03:04:05Z", true],
    ["2026-01-02T03:04:05.123+05:30", true],
    ["1700000000000", true],
    ["yesterday", false],
    ["2026-01-02 03:04", false],
  ])("isTimeValue(%j) is %s", (value, expected) => {
    expect(isTimeValue(value)).toBe(expected)
  })
})

describe("readTimeInput", () => {
  it.each([
    [" now-6h ", { value: "now-6h" }],
    ["1700000000", { value: "1700000000000" }],
    ["1700000000123", { value: "1700000000123" }],
    ["0946684799", { problem: "Times before the year 2000 are not accepted." }],
    ["2026-06-17 14:30", { value: String(Date.UTC(2026, 5, 17, 14, 30)) }],
    [
      "2026-06-17T14:30:15",
      { value: String(Date.UTC(2026, 5, 17, 14, 30, 15)) },
    ],
    [
      "1999-12-31 23:00",
      { problem: "Times before the year 2000 are not accepted." },
    ],
  ])("reads %j in UTC as %j", (input, read) => {
    expect(readTimeInput(input, "UTC")).toEqual(read)
  })

  it("reads a wall-clock time in the given zone", () => {
    expect(parseUserTime("2026-01-15 09:00", "America/New_York")).toBe(
      String(Date.UTC(2026, 0, 15, 14))
    )
  })

  it("reads a wall-clock time in the browser's zone when none is given", () => {
    expect(parseUserTime("2026-01-15 09:00", undefined)).toBe(
      String(new Date(2026, 0, 15, 9).getTime())
    )
  })

  it.each(["2026-02-30 10:00", "2026-01-15 25:00", "soon"])(
    "refuses %j with a hint",
    (input) => {
      expect(readTimeInput(input, "UTC").problem).toMatch(
        /^Enter a time like now-6h, now\/d or \d{4}-\d\d-\d\d \d\d:\d\d\.$/
      )
      expect(parseUserTime(input, "UTC")).toBeNull()
    }
  )

  it("refuses a wall-clock time skipped by a daylight saving change", () => {
    expect(parseUserTime("2026-03-08 02:30", "America/New_York")).toBeNull()
  })
})

describe("timeFormatHint", () => {
  it("shows the current minute in the zone", () => {
    expect(timeFormatHint("Asia/Kolkata", now)).toBe(
      "now-6h, now/d or 2026-06-17 20:00"
    )
  })
})

describe("zonedDateTime", () => {
  it.each([
    [now, "UTC", "2026-06-17 14:30:45"],
    [now, "Asia/Tokyo", "2026-06-17 23:30:45"],
    [iso(now), "America/Los_Angeles", "2026-06-17 07:30:45"],
    [new Date(now), "Europe/Berlin", "2026-06-17 16:30:45"],
    ["not a date", "UTC", "not a date"],
  ])("shows %j in %s as %j", (value, zone, text) => {
    expect(zonedDateTime(value, zone)).toBe(text)
  })

  it("shows the browser's wall clock without a zone", () => {
    const local = new Date(2026, 0, 2, 3, 4, 5, 6)
    expect(zonedDateTime(local, undefined)).toBe("2026-01-02 03:04:05")
    expect(formatDateTime(local)).toBe("2026-01-02 03:04:05")
    expect(formatDateTimeMs(local)).toBe("2026-01-02 03:04:05.006")
  })

  it("adds milliseconds on request", () => {
    expect(zonedDateTimeMs(now, "UTC")).toBe("2026-06-17 14:30:45.500")
    expect(zonedDateTimeMs("nope", "UTC")).toBe("nope")
  })

  it("shows an epoch value as a date and leaves an expression alone", () => {
    expect(zonedTimeValue(String(now), "UTC")).toBe("2026-06-17 14:30:45")
    expect(zonedTimeValue("now-1h", "UTC")).toBe("now-1h")
  })

  it("shows an ISO instant on the clock of the zone, never as ISO", () => {
    expect(zonedTimeValue("2026-12-08T14:00:29.000Z", "Asia/Kolkata")).toBe(
      "2026-12-08 19:30:29"
    )
    expect(zonedTimeValue("2026-12-08T14:00:29Z", "UTC")).toBe(
      "2026-12-08 14:00:29"
    )
  })
})

describe("zones", () => {
  it.each([
    [undefined, undefined, undefined],
    ["browser", "utc", undefined],
    [undefined, "utc", "UTC"],
    [undefined, "Asia/Tokyo", "Asia/Tokyo"],
    ["Europe/Paris", "utc", "Europe/Paris"],
    ["Not/AZone", undefined, undefined],
  ])(
    "displays panel zone %j on dashboard zone %j as %j",
    (panel, dashboard, zone) => {
      expect(displayZone(panel, dashboard)).toBe(zone)
    }
  )

  it.each([
    ["browser", true],
    ["utc", true],
    ["Asia/Tokyo", true],
    ["Mars/Base", false],
  ])("isZoneChoice(%j) is %s", (zone, expected) => {
    expect(isZoneChoice(zone)).toBe(expected)
  })

  it("offers the browser, UTC and every named zone", () => {
    const choices = zoneChoices()
    expect(choices.slice(0, 2)).toEqual(["browser", "utc"])
    expect(choices).toContain("Asia/Tokyo")
    expect(choices).not.toContain("UTC")
  })

  it.each([
    ["browser", "Browser time"],
    ["utc", "UTC"],
    ["Asia/Tokyo", "Asia/Tokyo"],
  ])("labels %j as %j", (zone, label) => {
    expect(zoneChoiceLabel(zone)).toBe(label)
  })

  it.each([
    ["utc", "UTC"],
    ["browser", browser],
    ["Asia/Tokyo", "Asia/Tokyo"],
    ["Not/AZone", browser],
  ])("names the zone %j as %j", (timezone, zone) => {
    expect(namedZone(timezone)).toBe(zone)
  })

  it("sends the browser's zone only for a browser-time dashboard", () => {
    expect(requestZone("browser")).toBe(browser)
    expect(requestZone("utc")).toBeUndefined()
  })

  it("measures a zone's offset", () => {
    expect(zoneOffsetMs(now, "Asia/Kolkata")).toBe(5.5 * 3_600_000)
    expect(zoneOffsetMs(now, "America/New_York")).toBe(-4 * 3_600_000)
  })

  it("names a zone's abbreviation", () => {
    expect(browserZoneName(new Date(now), "UTC")).toBe("UTC")
  })
})

describe("timeOptionsFor", () => {
  it.each([
    [{ timezone: "utc" }, { zone: undefined }],
    [{ timezone: "browser" }, { zone: browser }],
    [{ timezone: "Asia/Tokyo" }, { zone: "Asia/Tokyo" }],
    [{ timezone: "Nope/Zone" }, { zone: undefined }],
    [{ nowDelay: "30s" }, { nowDelayMs: 30_000 }],
    [{ nowDelay: "5m" }, { nowDelayMs: 300_000 }],
    [{ nowDelay: "2h" }, { nowDelayMs: 7_200_000 }],
    [{ nowDelay: "1d" }, { nowDelayMs: undefined }],
    [
      { weekStart: "sunday", fiscalYearStartMonth: 3 },
      { weekStart: "sunday", fiscalYearStartMonth: 3 },
    ],
  ] as const)("reads %j", (settings, options) => {
    expect(timeOptionsFor(settings)).toMatchObject(options)
  })
})

describe("resolveTime", () => {
  it.each([
    ["now", false, {}, now],
    ["now-1h", false, {}, now - 3_600_000],
    ["now+30s", false, {}, now + 30_000],
    ["now-2d", false, {}, Date.UTC(2026, 5, 15, 14, 30, 45, 500)],
    ["now-1w", false, {}, Date.UTC(2026, 5, 10, 14, 30, 45, 500)],
    ["now-1M", false, {}, Date.UTC(2026, 4, 17, 14, 30, 45, 500)],
    ["now-1y", false, {}, Date.UTC(2025, 5, 17, 14, 30, 45, 500)],
    ["now/s", false, {}, Date.UTC(2026, 5, 17, 14, 30, 45)],
    ["now/m", false, {}, Date.UTC(2026, 5, 17, 14, 30)],
    ["now/h", true, {}, Date.UTC(2026, 5, 17, 15) - 1],
    ["now/d", false, {}, Date.UTC(2026, 5, 17)],
    ["now/d", true, {}, Date.UTC(2026, 5, 18) - 1],
    ["now-1d/d", false, {}, Date.UTC(2026, 5, 16)],
    ["now/w", false, {}, Date.UTC(2026, 5, 15)],
    ["now/w", false, { weekStart: "sunday" }, Date.UTC(2026, 5, 14)],
    ["now/w", false, { weekStart: "saturday" }, Date.UTC(2026, 5, 13)],
    ["now/M", false, {}, Date.UTC(2026, 5, 1)],
    ["now/y", false, {}, Date.UTC(2026, 0, 1)],
    ["now/fQ", false, {}, Date.UTC(2026, 3, 1)],
    ["now/fQ", false, { fiscalYearStartMonth: 1 }, Date.UTC(2026, 4, 1)],
    ["now/fy", false, { fiscalYearStartMonth: 9 }, Date.UTC(2025, 9, 1)],
    ["now/fy", true, { fiscalYearStartMonth: 3 }, Date.UTC(2027, 3, 1) - 1],
    ["now/d", false, { zone: "Asia/Tokyo" }, Date.UTC(2026, 5, 16, 15)],
    ["now", false, { nowDelayMs: 60_000 }, now - 60_000],
    ["1700000000000", false, {}, 1_700_000_000_000],
    ["2026-01-02T03:04:05Z", false, {}, Date.UTC(2026, 0, 2, 3, 4, 5)],
  ] as const)(
    "resolves %j (round up %s, %j)",
    (value, roundUp, options, ms) => {
      expect(resolveTime(value, now, roundUp, options)).toBe(ms)
    }
  )

  it("clamps a month step to the last day of the shorter month", () => {
    const march31 = Date.UTC(2026, 2, 31, 12)
    expect(resolveTime("now-1M", march31, false)).toBe(
      Date.UTC(2026, 1, 28, 12)
    )
  })

  it.each(["now-99999999y", "garbage"])("is NaN for %j", (value) => {
    expect(resolveTime(value, now, false)).toBeNaN()
  })
})

describe("range checks", () => {
  it.each([
    ["now-1h", "now", true],
    ["now", "now-1h", false],
    ["garbage", "now", true],
  ])("isAbsoluteOrdered(%j, %j) is %s", (from, to, ordered) => {
    expect(isAbsoluteOrdered(from, to, now)).toBe(ordered)
  })

  it("isAbsoluteOrdered rounds in the zone it is given", () => {
    const to = String(Date.UTC(2026, 5, 16, 20))
    expect(isAbsoluteOrdered("now/d", to, now)).toBe(false)
    expect(isAbsoluteOrdered("now/d", to, now, { zone: "Asia/Kolkata" })).toBe(
      true
    )
  })

  it.each([
    ["now-400d", "now", false],
    ["now-401d", "now", true],
    ["garbage", "now", false],
  ])("isRangeTooLong(%j, %j) is %s", (from, to, long) => {
    expect(isRangeTooLong(from, to, now)).toBe(long)
  })
})

describe("rangePhrase", () => {
  it.each([
    ["now-1h", "now", "in the last hour"],
    ["now-15m", "now", "in the last 15 minutes"],
    ["now-90m", "now", "in the last 90 minutes"],
    ["now-1w", "now", "in the last week"],
    ["now-12h", "now", "in the last 12 hours"],
    ["now/d", "now", "so far today"],
    ["now-1d/d", "now-1d/d", "yesterday"],
    ["now-2h", "now-1h", "in the range 2 hours ago to 1 hour ago"],
  ])("phrases %j to %j as %j", (from, to, text) => {
    expect(rangePhrase(from, to)).toBe(text)
  })
})

describe("describeRange", () => {
  it.each([
    ["now-6h", "now", "Last 6 hours"],
    ["now-1d/d", "now-1d/d", "Yesterday"],
    ["now-90m", "now", "Last 90 minutes"],
    ["now-1w", "now", "Last 1 week"],
    ["now-2h", "now-1h", "2 hours ago to 1 hour ago"],
    ["now-1M", "now", "Last 1 month"],
    ["now-1h/h", "now", "now-1h/h to now"],
    ["now-3h", "now-0h", "now-3h to now-0h"],
  ])("describes %j to %j as %j", (from, to, text) => {
    expect(describeRange(from, to)).toBe(text)
  })

  it("prefers the caller's quick ranges", () => {
    expect(
      describeRange("now-6h", "now", [
        { label: "Shift", from: "now-6h", to: "now" },
      ])
    ).toBe("Shift")
  })

  it("describes absolute instants on one day in the zone", () => {
    expect(
      describeRange(
        "2020-03-01T10:00:00Z",
        "2020-03-01T11:30:00Z",
        undefined,
        "UTC"
      )
    ).toBe("Mar 1, 2020, 10:00 to 11:30 UTC")
  })

  it("describes instants on two days with the end day", () => {
    vi.useFakeTimers({ now, toFake: ["Date"] })
    expect(
      describeRange(
        "2026-03-01T22:00:00Z",
        "2026-03-02T01:00:00Z",
        undefined,
        "UTC"
      )
    ).toBe("Mar 1, 22:00 to Mar 2, 01:00 UTC")
  })

  it("shows epoch values as dates in the zone", () => {
    expect(
      describeRange(String(Date.UTC(2026, 0, 1)), "now", undefined, "UTC")
    ).toBe("2026-01-01 00:00:00 to now")
  })
})

describe("describeInstant", () => {
  it("describes an instant in the browser's zone", () => {
    const at = new Date(2019, 6, 4, 8, 5)
    expect(describeInstant(at.toISOString())).toBe(
      `Jul 4, 2019, 08:05 ${browserZoneName(at)}`
    )
  })

  it("leaves an unreadable value alone", () => {
    expect(describeInstant("soon")).toBe("soon")
  })
})

describe("describeDuration", () => {
  it.each([
    ["1h", "1 hour"],
    ["15m", "15 minutes"],
    ["2w", "2 weeks"],
    ["0h", null],
    ["1x", null],
  ])("describes %j as %j", (text, description) => {
    expect(describeDuration(text)).toBe(description)
  })
})

describe("exploreRange", () => {
  it("defaults to the last hour", () => {
    expect(exploreRange({})).toEqual({ from: "now-1h", to: "now" })
    expect(exploreRange({ from: "now-5m", to: "now-1m" })).toEqual({
      from: "now-5m",
      to: "now-1m",
    })
  })
})

describe("relative times", () => {
  it.each([
    [30_000, "Just now"],
    [5 * 60_000, "In 5 min"],
    [3 * 3_600_000, "In 3 h"],
    [30 * 3_600_000, "Tomorrow"],
    [10 * 86_400_000, "In 10 days"],
    [800 * 86_400_000, "In 2 years"],
    [-2_000, "Just now"],
    [-20_000, "20 s ago"],
    [-5 * 60_000, "5 min ago"],
    [-3 * 3_600_000, "3 h ago"],
    [-30 * 3_600_000, "Yesterday"],
    [-3 * 86_400_000, "3 days ago"],
    [-10 * 86_400_000, "Last week"],
    [-21 * 86_400_000, "3 weeks ago"],
    [-40 * 86_400_000, "Last month"],
    [-100 * 86_400_000, "3 months ago"],
    [-400 * 86_400_000, "Last year"],
    [-800 * 86_400_000, "2 years ago"],
  ])("formatShortRelative at %i ms is %j", (offset, text) => {
    expect(formatShortRelative(iso(now + offset), now)).toBe(text)
  })

  it("leaves an unreadable time alone", () => {
    expect(formatShortRelative("later", now)).toBe("later")
    expect(isSubMinuteOffset("later", now)).toBe(false)
  })

  it("ticks fast only while a time is within a minute", () => {
    expect(isSubMinuteOffset(iso(now - 59_000), now)).toBe(true)
    expect(isSubMinuteOffset(iso(now - 61_000), now)).toBe(false)
    expect(relativeTickMs(1)).toBe(1000)
    expect(relativeTickMs(0)).toBe(30_000)
  })
})

describe("refreshToMs", () => {
  it.each([
    [undefined, null],
    ["off", null],
    ["0s", null],
    ["1s", 5000],
    ["30s", 30_000],
    ["2m", 120_000],
    ["1h", 3_600_000],
    ["1d", 86_400_000],
    ["99999d", 2_147_483_647],
  ])("refreshToMs(%j) is %j", (value, ms) => {
    expect(refreshToMs(value)).toBe(ms)
  })
})
