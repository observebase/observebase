import { describe, expect, it } from "vitest"

import { formatDate, parseDate, zoneLabel } from "./date-format"

const at = Date.UTC(2026, 2, 7, 15, 4, 5, 9)

describe("formatDate", () => {
  it.each([
    ["YYYY-MM-DD HH:mm:ss.SSS", "2026-03-07 15:04:05.009"],
    ["YY M D H", "26 3 7 15"],
    ["hh:mm A", "03:04 PM"],
    ["h a", "3 pm"],
    ["on HH", "on 15"],
  ])("formats with %j in UTC", (format, text) => {
    expect(formatDate(at, format, true)).toBe(text)
  })

  it("formats the browser's wall clock by default", () => {
    const local = new Date(2026, 0, 1, 0, 30)
    expect(formatDate(local.getTime(), "hh:mm a")).toBe("12:30 am")
  })

  it("leaves an impossible time as its number", () => {
    expect(formatDate(Number.NaN, "YYYY")).toBe("NaN")
  })
})

describe("parseDate", () => {
  it.each([
    ["2026-03-07 15:04:05.009", "YYYY-MM-DD HH:mm:ss.SSS", at],
    ["26/3/7", "YY/M/D", Date.UTC(2026, 2, 7)],
    ["7.3.2026 3:04 pm", "D.M.YYYY h:mm a", Date.UTC(2026, 2, 7, 15, 4)],
    ["12 AM", "hh A", Date.UTC(1970, 0, 1, 0)],
    ["2026-02-30", "YYYY-MM-DD", null],
    ["yesterday", "YYYY-MM-DD", null],
  ])("parses %j as %j in UTC", (text, format, ms) => {
    expect(parseDate(text, format, true)).toBe(ms)
  })

  it("parses the browser's wall clock by default", () => {
    expect(parseDate("2026-01-02 03:04", "YYYY-MM-DD HH:mm")).toBe(
      new Date(2026, 0, 2, 3, 4).getTime()
    )
  })
})

describe("zoneLabel", () => {
  it("names the browser's zone", () => {
    expect(zoneLabel(at)).toMatch(/\S/)
  })
})
