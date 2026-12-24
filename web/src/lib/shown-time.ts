import { zonedDateTime } from "./time"

export type ShownTimeStyle = "numeric" | "short" | "clock"

const monthNames = [
  "Jan",
  "Feb",
  "Mar",
  "Apr",
  "May",
  "Jun",
  "Jul",
  "Aug",
  "Sep",
  "Oct",
  "Nov",
  "Dec",
]

type Parts = { date: string; day: string; clock: string }

function partsOf(value: string | number | Date, zone: string | undefined) {
  const text = zonedDateTime(value, zone)
  const seconds = text.slice(17, 19) === "00" ? "" : text.slice(16, 19)
  const month = monthNames[Number(text.slice(5, 7)) - 1] ?? ""
  return {
    date: text.slice(0, 10),
    day: `${Number(text.slice(8, 10))} ${month}`,
    clock: `${text.slice(11, 16)}${seconds}`,
  }
}

function dayOf(parts: Parts, style: ShownTimeStyle): string {
  if (style === "clock") return ""
  return `${style === "short" ? parts.day : parts.date} `
}

export function otherZone(zone: string | undefined): string | undefined {
  const browser = Intl.DateTimeFormat().resolvedOptions().timeZone
  return zone === browser ? undefined : zone
}

export function shownZone(zone: string | undefined): string {
  return zone === undefined ? "" : ` ${zone}`
}

export function shownTime(
  value: string | number | Date,
  zone: string | undefined,
  style: ShownTimeStyle = "numeric"
): string {
  const parts = partsOf(value, zone)
  return `${dayOf(parts, style)}${parts.clock}`
}

export function shownTimeSpan(
  from: string | number | Date,
  to: string | number | Date,
  zone: string | undefined,
  style: ShownTimeStyle = "numeric"
): string {
  const start = partsOf(from, zone)
  const end = partsOf(to, zone)
  const endDay = start.date === end.date ? "" : dayOf(end, style)
  return `${dayOf(start, style)}${start.clock} to ${endDay}${end.clock}`
}
