import { timePickerDefaults, type Dashboard } from "@/spec"

export const quickRanges: QuickRange[] = [
  { label: "Last 5 minutes", from: "now-5m", to: "now" },
  { label: "Last 15 minutes", from: "now-15m", to: "now" },
  { label: "Last 30 minutes", from: "now-30m", to: "now" },
  { label: "Last 1 hour", from: "now-1h", to: "now" },
  { label: "Last 3 hours", from: "now-3h", to: "now" },
  { label: "Last 6 hours", from: "now-6h", to: "now" },
  { label: "Last 12 hours", from: "now-12h", to: "now" },
  { label: "Last 24 hours", from: "now-24h", to: "now" },
  { label: "Last 2 days", from: "now-2d", to: "now" },
  { label: "Last 7 days", from: "now-7d", to: "now" },
  { label: "Last 30 days", from: "now-30d", to: "now" },
  { label: "Today so far", from: "now/d", to: "now" },
  { label: "Yesterday", from: "now-1d/d", to: "now-1d/d" },
]

const rfc3339Source =
  "[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}(\\.[0-9]{1,9})?(Z|[+-][0-9]{2}:[0-9]{2})"
const rfc3339 = new RegExp(`^${rfc3339Source}$`)
const timeExpression = new RegExp(
  `^(now([+-][1-9][0-9]*[smhdwMy])?(\\/(fy|fQ|[smhdwMy]))?|${rfc3339Source})$`
)
const epochMillis = /^[0-9]{10,15}$/
const epochSecondsLength = 10
const earliestEpochMs = Date.UTC(2000, 0, 1)
const relativeExpression =
  /^now(?:([+-])([0-9]+)([smhdwMy]))?(?:\/(fy|fQ|[smhdwMy]))?$/
const localDateTime =
  /^(\d{4})-(\d{2})-(\d{2})[ T](\d{2}):(\d{2})(?::(\d{2}))?$/

export function isTimeValue(value: string): boolean {
  return timeExpression.test(value) || epochMillis.test(value)
}

type UserTime = { value: string } | { problem: "invalid" | "early" }

function localTimeMs(text: string, zone: string | undefined): number | null {
  const match = localDateTime.exec(text)
  if (!match) return null
  const [year = 0, month = 0, day = 0, hour = 0, minute = 0, second = 0] = match
    .slice(1)
    .map((part: string | undefined) => (part === undefined ? 0 : Number(part)))
  const ms =
    zone === undefined
      ? new Date(year, month - 1, day, hour, minute, second).getTime()
      : fromLocal(zone, year, month - 1, day, hour, minute, second)
  const wanted = `${match[1]}-${match[2]}-${match[3]} ${pad(hour)}:${pad(minute)}:${pad(second)}`
  return Number.isNaN(ms) || zonedDateTime(ms, zone) !== wanted ? null : ms
}

function readUserTime(input: string, zone: string | undefined): UserTime {
  const text = input.trim()
  if (epochMillis.test(text)) {
    const ms =
      text.length === epochSecondsLength ? Number(text) * 1000 : Number(text)
    return ms >= earliestEpochMs ? { value: String(ms) } : { problem: "early" }
  }
  if (isTimeValue(text)) return { value: text }
  const ms = localTimeMs(text, zone)
  if (ms === null) return { problem: "invalid" }
  return ms >= earliestEpochMs ? { value: String(ms) } : { problem: "early" }
}

export function readTimeInput(
  input: string,
  zone: string | undefined
):
  | { value: string; problem?: undefined }
  | { value?: undefined; problem: string } {
  const read = readUserTime(input, zone)
  if ("value" in read) return read
  return {
    problem:
      read.problem === "early"
        ? "Times before the year 2000 are not accepted."
        : `Enter a time like ${timeFormatHint(zone)}.`,
  }
}

export function parseUserTime(
  input: string,
  zone: string | undefined
): string | null {
  return readTimeInput(input, zone).value ?? null
}

export function timeFormatHint(
  zone: string | undefined,
  now: number = Date.now()
): string {
  return `now-6h, now/d or ${zonedDateTime(now, zone).slice(0, 16)}`
}

function pad(value: number): string {
  return String(value).padStart(2, "0")
}

export function zonedDateTime(
  value: string | number | Date,
  zone: string | undefined
): string {
  const date = value instanceof Date ? value : new Date(value)
  if (Number.isNaN(date.getTime())) return String(value)
  if (zone === undefined) {
    return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}:${pad(date.getSeconds())}`
  }
  const at = zoneFields(date.getTime(), zone)
  return `${at.year}-${pad(at.month)}-${pad(at.day)} ${pad(at.hour)}:${pad(at.minute)}:${pad(at.second)}`
}

export function zonedDateTimeMs(
  value: string | number | Date,
  zone: string | undefined
): string {
  const date = value instanceof Date ? value : new Date(value)
  if (Number.isNaN(date.getTime())) return String(value)
  return `${zonedDateTime(date, zone)}.${String(date.getMilliseconds()).padStart(3, "0")}`
}

export function zonedTimeValue(
  value: string,
  zone: string | undefined
): string {
  if (epochMillis.test(value)) return zonedDateTime(Number(value), zone)
  return rfc3339.test(value) ? zonedDateTime(value, zone) : value
}

export function formatDateTime(value: string | number | Date): string {
  return zonedDateTime(value, undefined)
}

export function formatDateTimeMs(value: string | number | Date): string {
  return zonedDateTimeMs(value, undefined)
}

export function displayZone(
  panelZone: string | undefined,
  dashboardZone: string | undefined
): string | undefined {
  const zone = panelZone ?? dashboardZone
  if (zone === undefined || zone === "browser") return undefined
  return zone === "utc" ? "UTC" : knownZone(zone)
}

export function isZoneChoice(zone: string): boolean {
  return zone === "browser" || zone === "utc" || knownZone(zone) !== undefined
}

export function zoneChoices(): string[] {
  const named = Intl.supportedValuesOf("timeZone").filter(
    (zone) => zone !== "UTC"
  )
  return ["browser", "utc", ...named]
}

export function zoneChoiceLabel(zone: string): string {
  if (zone === "browser") return "Browser time"
  return zone === "utc" ? "UTC" : zone
}

type TimeUnit = "s" | "m" | "h" | "d" | "w" | "M" | "y"

const unitNames: Record<TimeUnit, string> = {
  s: "second",
  m: "minute",
  h: "hour",
  d: "day",
  w: "week",
  M: "month",
  y: "year",
}

const maxRelativeCount = 2147483647

function isTimeUnit(value: string | undefined): value is TimeUnit {
  return value !== undefined && Object.hasOwn(unitNames, value)
}

function describeRelativeRange(from: string, to: string): string | null {
  if (to !== "now" || !isTimeValue(from)) return null
  const match = relativeExpression.exec(from)
  if (!match || match[1] !== "-" || match[4]) return null
  const count = Number(match[2])
  if (!Number.isSafeInteger(count) || count > maxRelativeCount) return null
  if (!isTimeUnit(match[3])) return null
  return `Last ${durationText(count, match[3])}`
}

function agoText(value: string): string | null {
  if (value === "now") return "now"
  const match = /^now-([1-9][0-9]*)([smhdwMy])$/.exec(value)
  if (!match) return null
  const count = Number(match[1])
  if (!Number.isSafeInteger(count) || count > maxRelativeCount) return null
  if (!isTimeUnit(match[2])) return null
  return `${durationText(count, match[2])} ago`
}

function describeAgoRange(from: string, to: string): string | null {
  const start = agoText(from)
  const end = agoText(to)
  return start === null || end === null ? null : `${start} to ${end}`
}

function durationText(count: number, unit: TimeUnit): string {
  return `${count} ${unitNames[unit]}${count === 1 ? "" : "s"}`
}

export function describeDuration(text: string): string | null {
  const match = /^([1-9][0-9]*)([smhdwMy])$/.exec(text)
  if (!match) return null
  const count = Number(match[1])
  if (!Number.isSafeInteger(count) || !isTimeUnit(match[2])) return null
  return durationText(count, match[2])
}

export function exploreRange(search: {
  from?: string | undefined
  to?: string | undefined
}): {
  from: string
  to: string
} {
  return { from: search.from ?? "now-1h", to: search.to ?? "now" }
}

export type QuickRange = { label: string; from: string; to: string }

export function describeRange(
  from: string,
  to: string,
  ranges: QuickRange[] = quickRanges,
  zone?: string
): string {
  const quick = ranges.find((range) => range.from === from && range.to === to)
  return (
    quick?.label ??
    describeRelativeRange(from, to) ??
    describeAgoRange(from, to) ??
    describeInstantRange(from, to, zone) ??
    `${zonedTimeValue(from, zone)} to ${zonedTimeValue(to, zone)}`
  )
}

const lastPhrase = /^Last (?:1 )?(.+)$/
const dayPhrases = new Map([
  ["Today so far", "so far today"],
  ["Yesterday", "yesterday"],
])

export function rangePhrase(from: string, to: string, zone?: string): string {
  const label = describeRange(from, to, quickRanges, zone)
  const last = lastPhrase.exec(label)?.[1]
  if (last !== undefined) return `in the last ${last}`
  return dayPhrases.get(label) ?? `in the range ${label}`
}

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

type ClockFields = {
  year: number
  month: number
  day: number
  hour: number
  minute: number
}

function clockFields(date: Date, zone: string | undefined): ClockFields {
  if (zone === undefined) {
    return {
      year: date.getFullYear(),
      month: date.getMonth(),
      day: date.getDate(),
      hour: date.getHours(),
      minute: date.getMinutes(),
    }
  }
  return localTime(date.getTime(), zone)
}

function dayText(at: ClockFields, withYear: boolean): string {
  return `${monthNames[at.month]} ${at.day}${withYear ? `, ${at.year}` : ""}`
}

function clockText(at: ClockFields): string {
  return `${pad(at.hour)}:${pad(at.minute)}`
}

function describeInstantRange(
  from: string,
  to: string,
  zone: string | undefined
): string | null {
  if (!rfc3339.test(from) || !rfc3339.test(to)) return null
  const end = new Date(to)
  const start = clockFields(new Date(from), zone)
  const finish = clockFields(end, zone)
  const thisYear = clockFields(new Date(), zone).year
  const withYear = start.year !== thisYear || finish.year !== thisYear
  const day = (at: ClockFields) => dayText(at, withYear)
  const endText =
    day(start) === day(finish)
      ? clockText(finish)
      : `${day(finish)}, ${clockText(finish)}`
  return `${day(start)}, ${clockText(start)} to ${endText} ${browserZoneName(end, zone)}`
}

export function describeInstant(value: string): string {
  const date = new Date(value)
  if (Number.isNaN(date.getTime())) return value
  const at = clockFields(date, undefined)
  const withYear = at.year !== new Date().getFullYear()
  return `${dayText(at, withYear)}, ${clockText(at)} ${browserZoneName(date)}`
}

export function browserZoneName(at: Date, zone?: string): string {
  const part = new Intl.DateTimeFormat(undefined, {
    timeZone: zone,
    timeZoneName: "short",
  })
    .formatToParts(at)
    .find((item) => item.type === "timeZoneName")
  return part?.value ?? "local time"
}

const absoluteUnitMs: Readonly<Record<string, number>> = {
  s: 1000,
  m: 60_000,
  h: 3_600_000,
}

const monthsPerUnit: Record<string, number> = { M: 1, y: 12, fQ: 3, fy: 12 }

const weekStartDay = { sunday: 0, monday: 1, saturday: 6 }

const nowDelayPattern = /^([1-9][0-9]{0,4})([smh])$/

const maxResolvedYear = 9999

export type TimeOptions = {
  zone?: string | undefined
  weekStart?: Dashboard["weekStart"] | undefined
  fiscalYearStartMonth?: number | undefined
  nowDelayMs?: number | undefined
}

type TimeSettings = {
  [K in "timezone" | "weekStart" | "fiscalYearStartMonth" | "nowDelay"]?:
    Dashboard[K] | undefined
}

function browserZone(): string {
  return Intl.DateTimeFormat().resolvedOptions().timeZone
}

export function namedZone(timezone: string): string {
  if (timezone === "utc") return "UTC"
  return timezone === "browser"
    ? browserZone()
    : (knownZone(timezone) ?? browserZone())
}

export function requestZone(timezone: string | undefined): string | undefined {
  return timezone === "browser" ? browserZone() : undefined
}

export function knownZone(zone: string | undefined): string | undefined {
  if (zone === undefined) return undefined
  try {
    new Intl.DateTimeFormat("en-US", { timeZone: zone })
    return zone
  } catch {
    return undefined
  }
}

function nowDelayMs(value: string | undefined): number | undefined {
  const match = value === undefined ? null : nowDelayPattern.exec(value)
  const unitMs = match ? absoluteUnitMs[match[2] ?? ""] : undefined
  if (!match || unitMs === undefined) return undefined
  return Number(match[1]) * unitMs
}

export function timeOptionsFor(settings: TimeSettings): TimeOptions {
  const { timezone } = settings
  const zone =
    timezone === "browser"
      ? browserZone()
      : timezone === "utc"
        ? undefined
        : timezone
  return {
    zone: knownZone(zone),
    weekStart: settings.weekStart,
    fiscalYearStartMonth: settings.fiscalYearStartMonth,
    nowDelayMs: nowDelayMs(settings.nowDelay),
  }
}

const zoneFormats = new Map<string, Intl.DateTimeFormat>()

function zoneFormat(zone: string): Intl.DateTimeFormat {
  let format = zoneFormats.get(zone)
  if (!format) {
    format = new Intl.DateTimeFormat("en-US", {
      timeZone: zone,
      hourCycle: "h23",
      year: "numeric",
      month: "numeric",
      day: "numeric",
      hour: "numeric",
      minute: "numeric",
      second: "numeric",
    })
    zoneFormats.set(zone, format)
  }
  return format
}

function zoneFields(utcMs: number, zone: string) {
  const parts = zoneFormat(zone).formatToParts(new Date(utcMs))
  const part = (type: string) =>
    Number(parts.find((candidate) => candidate.type === type)?.value)
  return {
    year: part("year"),
    month: part("month"),
    day: part("day"),
    hour: part("hour"),
    minute: part("minute"),
    second: part("second"),
  }
}

export function zoneOffsetMs(utcMs: number, zone: string): number {
  const at = zoneFields(utcMs, zone)
  const localAsUtc = Date.UTC(
    at.year,
    at.month - 1,
    at.day,
    at.hour,
    at.minute,
    at.second
  )
  return localAsUtc - Math.floor(utcMs / 1000) * 1000
}

type LocalTime = {
  year: number
  month: number
  day: number
  hour: number
  minute: number
  second: number
  millisecond: number
  weekday: number
}

function localTime(utcMs: number, zone: string): LocalTime {
  const shifted = new Date(utcMs + zoneOffsetMs(utcMs, zone))
  return {
    year: shifted.getUTCFullYear(),
    month: shifted.getUTCMonth(),
    day: shifted.getUTCDate(),
    hour: shifted.getUTCHours(),
    minute: shifted.getUTCMinutes(),
    second: shifted.getUTCSeconds(),
    millisecond: shifted.getUTCMilliseconds(),
    weekday: shifted.getUTCDay(),
  }
}

function fromLocal(
  zone: string,
  year: number,
  month: number,
  day: number,
  hour = 0,
  minute = 0,
  second = 0,
  millisecond = 0
): number {
  const guess = Date.UTC(year, month, day, hour, minute, second, millisecond)
  if (Number.isNaN(guess)) return NaN
  const guessOffset = zoneOffsetMs(guess, zone)
  const candidate = guess - guessOffset
  const candidateOffset = zoneOffsetMs(candidate, zone)
  return candidateOffset === guessOffset ? candidate : guess - candidateOffset
}

function addMonthsClamped(ms: number, months: number, zone: string): number {
  const local = localTime(ms, zone)
  const first = new Date(Date.UTC(local.year, local.month + months, 1))
  const year = first.getUTCFullYear()
  const month = first.getUTCMonth()
  const lastDay = new Date(Date.UTC(year, month + 1, 0)).getUTCDate()
  return fromLocal(
    zone,
    year,
    month,
    Math.min(local.day, lastDay),
    local.hour,
    local.minute,
    local.second,
    local.millisecond
  )
}

function advance(ms: number, count: number, unit: string, zone: string) {
  const months = Object.hasOwn(monthsPerUnit, unit)
    ? monthsPerUnit[unit]
    : undefined
  if (months !== undefined) {
    return addMonthsClamped(ms, months * count, zone)
  }
  if (unit === "d" || unit === "w") {
    const local = localTime(ms, zone)
    return fromLocal(
      zone,
      local.year,
      local.month,
      local.day + (unit === "w" ? 7 : 1) * count,
      local.hour,
      local.minute,
      local.second,
      local.millisecond
    )
  }
  return ms + count * (absoluteUnitMs[unit] ?? Number.NaN)
}

function startOf(
  ms: number,
  unit: string,
  zone: string,
  options: TimeOptions
): number {
  const local = localTime(ms, zone)
  const { year, month, day } = local
  const monthsIntoFiscalYear =
    (month - (options.fiscalYearStartMonth ?? 0) + 12) % 12
  switch (unit) {
    case "s":
      return Math.floor(ms / 1000) * 1000
    case "m":
      return ms - local.second * 1000 - local.millisecond
    case "h":
      return (
        ms - local.minute * 60_000 - local.second * 1000 - local.millisecond
      )
    case "d":
      return fromLocal(zone, year, month, day)
    case "w": {
      const first = weekStartDay[options.weekStart ?? "monday"]
      return fromLocal(
        zone,
        year,
        month,
        day - ((local.weekday - first + 7) % 7)
      )
    }
    case "M":
      return fromLocal(zone, year, month, 1)
    case "fQ":
      return fromLocal(zone, year, month - (monthsIntoFiscalYear % 3), 1)
    case "fy":
      return fromLocal(zone, year, month - monthsIntoFiscalYear, 1)
    default:
      return fromLocal(zone, year, 0, 1)
  }
}

function inResolvedYears(ms: number): boolean {
  if (Number.isNaN(ms)) return false
  const year = new Date(ms).getUTCFullYear()
  return year >= 1 && year <= maxResolvedYear
}

export function resolveTime(
  value: string,
  now: number,
  roundUp: boolean,
  options: TimeOptions = {}
): number {
  const match = relativeExpression.exec(value)
  if (!match) {
    return epochMillis.test(value) ? Number(value) : Date.parse(value)
  }
  const zone = options.zone ?? "UTC"
  let time = now - (options.nowDelayMs ?? 0)
  if (match[2] && match[3]) {
    const count = Number(match[2]) * (match[1] === "-" ? -1 : 1)
    time = advance(time, count, match[3], zone)
  }
  if (match[4] && inResolvedYears(time)) {
    const start = startOf(time, match[4], zone, options)
    time = roundUp ? advance(start, 1, match[4], zone) - 1 : start
  }
  return inResolvedYears(time) ? time : NaN
}

export function isAbsoluteOrdered(
  from: string,
  to: string,
  now = Date.now(),
  options: TimeOptions = {}
): boolean {
  const start = resolveTime(from, now, false, options)
  const end = resolveTime(to, now, true, options)
  if (Number.isNaN(start) || Number.isNaN(end)) return true
  return start < end
}

export const maxRangeDays = 400

export function isRangeTooLong(
  from: string,
  to: string,
  now = Date.now(),
  options: TimeOptions = {}
): boolean {
  const start = resolveTime(from, now, false, options)
  const end = resolveTime(to, now, true, options)
  if (Number.isNaN(start) || Number.isNaN(end)) return false
  return end - start > maxRangeDays * 86_400_000
}

const slowRelativeTickMs = 30_000
const fastRelativeTickMs = 1000

export function isSubMinuteOffset(iso: string, now: number): boolean {
  const target = Date.parse(iso)
  return !Number.isNaN(target) && Math.abs(target - now) < 60_000
}

export function relativeTickMs(fastCount: number): number {
  return fastCount > 0 ? fastRelativeTickMs : slowRelativeTickMs
}

export function formatShortRelative(iso: string, now = Date.now()): string {
  const target = Date.parse(iso)
  if (Number.isNaN(target)) return iso
  const diff = target - now
  const abs = Math.abs(diff)
  const s = Math.floor(abs / 1000)
  const m = Math.floor(abs / 60_000)
  const h = Math.floor(abs / 3_600_000)
  const d = Math.floor(abs / 86_400_000)
  if (diff > 0) {
    if (s < 60) return "Just now"
    if (m < 60) return `In ${m} min`
    if (h < 24) return `In ${h} h`
    if (d === 1) return "Tomorrow"
    if (d < 730) return `In ${d} days`
    return `In ${Math.floor(d / 365)} years`
  }
  if (s < 5) return "Just now"
  if (s < 60) return `${s} s ago`
  if (m < 60) return `${m} min ago`
  if (h < 24) return `${h} h ago`
  if (d === 1) return "Yesterday"
  if (d < 7) return `${d} days ago`
  if (d < 14) return "Last week"
  if (d < 30) return `${Math.floor(d / 7)} weeks ago`
  if (d < 365) {
    const months = Math.floor(d / 30)
    return months === 1 ? "Last month" : `${months} months ago`
  }
  const years = Math.floor(d / 365)
  return years === 1 ? "Last year" : `${years} years ago`
}

export const refreshOptions = ["off", ...timePickerDefaults.refreshIntervals]

export const refreshPattern = /^[1-9][0-9]{0,4}[smhd]$/

export const liveNowRefresh = "5s"

const refreshUnitMs: Readonly<Record<string, number>> = {
  s: 1000,
  m: 60_000,
  h: 3_600_000,
  d: 86_400_000,
}
const minRefreshMs = 5000
const maxRefreshMs = 2_147_483_647

export function refreshToMs(value: string | undefined): number | null {
  if (value === undefined || !refreshPattern.test(value)) return null
  const unitMs = refreshUnitMs[value.slice(-1)]
  if (unitMs === undefined) return null
  const ms = Number(value.slice(0, -1)) * unitMs
  return Math.min(Math.max(ms, minRefreshMs), maxRefreshMs)
}
