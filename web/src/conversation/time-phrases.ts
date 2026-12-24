import { zoneOffsetMs } from "@/lib/time"

type TimeUnit = "minute" | "hour" | "day" | "week"

type Clock = { hour: number; minute: number }

export type TimeSpan =
  | { kind: "last"; amount: number; unit: TimeUnit }
  | { kind: "since"; at: Clock }
  | { kind: "day"; day: "today" | "yesterday"; hours: [Clock, Clock] | null }

export type TimePhrase = { start: number; end: number; span: TimeSpan }

const edgeBefore = "(?<![\\p{L}\\p{Nd}:])"
const edgeAfter = "(?![\\p{L}\\p{Nd}:])"
const clock = "(\\d{1,2})(?::(\\d{2}))?\\s?(am|pm)?"
const units: Record<string, TimeUnit> = {
  m: "minute",
  min: "minute",
  mins: "minute",
  minute: "minute",
  minutes: "minute",
  h: "hour",
  hr: "hour",
  hrs: "hour",
  hour: "hour",
  hours: "hour",
  d: "day",
  day: "day",
  days: "day",
  w: "week",
  wk: "week",
  wks: "week",
  week: "week",
  weeks: "week",
}
const unitNames = Object.keys(units).sort((a, b) => b.length - a.length)

const lastPattern = new RegExp(
  `${edgeBefore}(?:last|past|previous)\\s+(?:(\\d{1,4})\\s?|(?:a|an|one)\\s+)?(${unitNames.join("|")})${edgeAfter}`,
  "giu"
)
const sincePattern = new RegExp(
  `${edgeBefore}since\\s+${clock}${edgeAfter}`,
  "giu"
)
const dayRangePattern = new RegExp(
  `${edgeBefore}(today|yesterday)(?:\\s+(?:from|between))?\\s+${clock}\\s?(?:to|until|till|and|-)\\s?${clock}${edgeAfter}`,
  "giu"
)
const dayPattern = new RegExp(
  `${edgeBefore}(today|yesterday)${edgeAfter}`,
  "giu"
)

function clockOf(
  hourText: string | undefined,
  minuteText: string | undefined,
  meridiem: string | undefined
): Clock | null {
  if (hourText === undefined) return null
  let hour = Number(hourText)
  const minute = minuteText === undefined ? 0 : Number(minuteText)
  if (minute > 59) return null
  const half = meridiem?.toLowerCase()
  if (half !== undefined) {
    if (hour < 1 || hour > 12) return null
    hour = (hour % 12) + (half === "pm" ? 12 : 0)
  }
  return hour > 23 ? null : { hour, minute }
}

function dayOf(text: string | undefined): "today" | "yesterday" {
  return text?.toLowerCase() === "yesterday" ? "yesterday" : "today"
}

function lastSpan(match: RegExpExecArray): TimeSpan | null {
  const [, amountText, unitText = ""] = match
  const word = unitText.toLowerCase()
  const unit = units[word]
  if (unit === undefined) return null
  if (amountText === undefined) {
    return word.length < 3 ? null : { kind: "last", amount: 1, unit }
  }
  const amount = Number(amountText)
  return amount < 1 ? null : { kind: "last", amount, unit }
}

function sinceSpan(match: RegExpExecArray): TimeSpan | null {
  const [, hour, minute, meridiem] = match
  if (minute === undefined && meridiem === undefined) return null
  const at = clockOf(hour, minute, meridiem)
  return at === null ? null : { kind: "since", at }
}

function dayRangeSpan(match: RegExpExecArray): TimeSpan | null {
  const [, day, h1, m1, a1, h2, m2, a2] = match
  const shared = a2 !== undefined && Number(h1) <= Number(h2) ? a2 : undefined
  const from = clockOf(h1, m1, a1 ?? shared)
  const to = clockOf(h2, m2, a2)
  if (from === null || to === null) return null
  if (from.hour * 60 + from.minute >= to.hour * 60 + to.minute) return null
  return { kind: "day", day: dayOf(day), hours: [from, to] }
}

function daySpan(match: RegExpExecArray): TimeSpan {
  return { kind: "day", day: dayOf(match[1]), hours: null }
}

const readers: [RegExp, (match: RegExpExecArray) => TimeSpan | null][] = [
  [dayRangePattern, dayRangeSpan],
  [lastPattern, lastSpan],
  [sincePattern, sinceSpan],
  [dayPattern, daySpan],
]

export function timePhrases(text: string): TimePhrase[] {
  const found: TimePhrase[] = []
  for (const [pattern, read] of readers) {
    for (const match of text.matchAll(pattern)) {
      const span = read(match)
      if (span === null) continue
      const start = match.index
      const end = start + match[0].length
      if (found.some((other) => start < other.end && other.start < end)) {
        continue
      }
      found.push({ start, end, span })
    }
  }
  return found.sort((a, b) => a.start - b.start)
}

function pad(value: number): string {
  return String(value).padStart(2, "0")
}

function clockText(at: Clock): string {
  return `${pad(at.hour)}:${pad(at.minute)}`
}

export function timeLabel(span: TimeSpan): string {
  switch (span.kind) {
    case "last":
      return `Last ${span.amount} ${span.unit}${span.amount === 1 ? "" : "s"}`
    case "since":
      return `Since ${clockText(span.at)}`
    case "day": {
      const day = span.day === "today" ? "Today" : "Yesterday"
      return span.hours === null
        ? day
        : `${day} ${clockText(span.hours[0])} to ${clockText(span.hours[1])}`
    }
  }
}

export const timeChoices: readonly string[] = [
  "last 15 minutes",
  "last hour",
  "last 6 hours",
  "last 24 hours",
  "today",
  "yesterday",
]

const unitLetters: Record<TimeUnit, [string, number]> = {
  minute: ["m", 1],
  hour: ["h", 1],
  day: ["d", 1],
  week: ["d", 7],
}

const dayMs = 86_400_000
const midnight: Clock = { hour: 0, minute: 0 }

function wallClockMs(
  now: number,
  zone: string,
  daysBack: number,
  at: Clock
): number {
  const local = new Date(now + zoneOffsetMs(now, zone))
  const asUtc = Date.UTC(
    local.getUTCFullYear(),
    local.getUTCMonth(),
    local.getUTCDate() - daysBack,
    at.hour,
    at.minute
  )
  return asUtc - zoneOffsetMs(asUtc - zoneOffsetMs(asUtc, zone), zone)
}

export function timeWindow(
  span: TimeSpan,
  now: number,
  zone: string
): { from: string; to: string } {
  switch (span.kind) {
    case "last": {
      const [letter, factor] = unitLetters[span.unit]
      return { from: `now-${span.amount * factor}${letter}`, to: "now" }
    }
    case "since": {
      const today = wallClockMs(now, zone, 0, span.at)
      const from = today > now ? today - dayMs : today
      return { from: String(from), to: "now" }
    }
    case "day": {
      const back = span.day === "today" ? 0 : 1
      if (span.hours !== null) {
        return {
          from: String(wallClockMs(now, zone, back, span.hours[0])),
          to: String(wallClockMs(now, zone, back, span.hours[1])),
        }
      }
      const from = String(wallClockMs(now, zone, back, midnight))
      return back === 0
        ? { from, to: "now" }
        : { from, to: String(wallClockMs(now, zone, 0, midnight)) }
    }
  }
}
