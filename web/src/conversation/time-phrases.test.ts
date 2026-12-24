import { describe, expect, it } from "vitest"

import { timeChoices, timeLabel, timePhrases, timeWindow } from "./time-phrases"

function found(text: string) {
  return timePhrases(text).map((phrase) => ({
    text: text.slice(phrase.start, phrase.end),
    label: timeLabel(phrase.span),
  }))
}

describe("time phrases", () => {
  it.each([
    ["errors in the last hour", "last hour", "Last 1 hour"],
    ["p99 over the last 15 minutes", "last 15 minutes", "Last 15 minutes"],
    ["Last 6 hours of 5xx", "Last 6 hours", "Last 6 hours"],
    ["the past 2 days", "past 2 days", "Last 2 days"],
    ["previous week", "previous week", "Last 1 week"],
    ["last 30m please", "last 30m", "Last 30 minutes"],
    ["last 1h", "last 1h", "Last 1 hour"],
    ["in the last a day", "last a day", "Last 1 day"],
    ["what rose since 13:40?", "since 13:40", "Since 13:40"],
    ["since 9am", "since 9am", "Since 09:00"],
    ["since 1:30 pm", "since 1:30 pm", "Since 13:30"],
    ["since 12am", "since 12am", "Since 00:00"],
    ["errors today", "today", "Today"],
    ["Yesterday was bad", "Yesterday", "Yesterday"],
    ["yesterday 9 to 11", "yesterday 9 to 11", "Yesterday 09:00 to 11:00"],
    [
      "yesterday from 9:15 to 10:45",
      "yesterday from 9:15 to 10:45",
      "Yesterday 09:15 to 10:45",
    ],
    [
      "today between 1 and 3pm",
      "today between 1 and 3pm",
      "Today 13:00 to 15:00",
    ],
    ["today 9-11", "today 9-11", "Today 09:00 to 11:00"],
  ])("%j finds %j as %j", (text, phrase, label) => {
    expect(found(text)).toEqual([{ text: phrase, label }])
  })

  it.each([
    "since 2020",
    "since 9",
    "since 25:00",
    "since 13:75",
    "the last one",
    "last m",
    "last 0 hours",
    "lastly an hour",
    "todays",
    "yesterdays",
    "since 13am",
    "pastdays",
    "at 13:40",
  ])("%j holds no time phrase", (text) => {
    expect(found(text)).toEqual([])
  })

  it("keeps a day without a backwards range", () => {
    expect(found("yesterday 11 to 9")).toEqual([
      { text: "yesterday", label: "Yesterday" },
    ])
  })

  it("finds several phrases in order", () => {
    expect(found("compare today with yesterday and the last 6 hours")).toEqual([
      { text: "today", label: "Today" },
      { text: "yesterday", label: "Yesterday" },
      { text: "last 6 hours", label: "Last 6 hours" },
    ])
  })

  it("offers choices that are themselves time phrases", () => {
    for (const choice of timeChoices) {
      expect(found(choice).map((phrase) => phrase.text)).toEqual([choice])
    }
  })
})

describe("timeWindow", () => {
  const now = Date.parse("2026-12-05T14:30:00Z")
  const at = (iso: string) => String(Date.parse(iso))
  const windowOf = (text: string, zone = "UTC") => {
    const span = timePhrases(text)[0]?.span
    return span === undefined ? null : timeWindow(span, now, zone)
  }

  it.each<[string, string, { from: string; to: string }]>([
    ["last hour", "UTC", { from: "now-1h", to: "now" }],
    ["past 15 minutes", "UTC", { from: "now-15m", to: "now" }],
    ["last 2 weeks", "UTC", { from: "now-14d", to: "now" }],
    ["since 13:40", "UTC", { from: at("2026-12-05T13:40:00Z"), to: "now" }],
    ["since 15:00", "UTC", { from: at("2026-12-04T15:00:00Z"), to: "now" }],
    ["today", "UTC", { from: at("2026-12-05T00:00:00Z"), to: "now" }],
    [
      "yesterday",
      "UTC",
      { from: at("2026-12-04T00:00:00Z"), to: at("2026-12-05T00:00:00Z") },
    ],
    [
      "yesterday 9 to 11",
      "UTC",
      { from: at("2026-12-04T09:00:00Z"), to: at("2026-12-04T11:00:00Z") },
    ],
    [
      "today 9 to 11",
      "Asia/Kolkata",
      { from: at("2026-12-05T03:30:00Z"), to: at("2026-12-05T05:30:00Z") },
    ],
    [
      "since 13:40",
      "America/New_York",
      { from: at("2026-12-04T18:40:00Z"), to: "now" },
    ],
  ])("reads %s in %s", (text, zone, window) => {
    expect(windowOf(text, zone)).toEqual(window)
  })
})
