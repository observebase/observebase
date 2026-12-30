import { shownTime, shownTimeSpan, shownZone } from "@/lib/shown-time"

type AnchorKind =
  | "time"
  | "range"
  | "series"
  | "point"
  | "row"
  | "column"
  | "cell"
  | "bar"
  | "segment"
  | "heat_cell"
  | "slice"
  | "value"
  | "log_line"
  | "span"
  | "element"
  | "text"
  | "title"
  | "variable"
  | "position"

type AnchorPos = { x: number; y: number }

type AnchorWindow = { from: string; to: string }

export type Anchor = {
  kind: AnchorKind
  pos: AnchorPos
  from?: string
  to?: string
  series?: Record<string, string>
  row?: Record<string, string>
  column?: string
  category?: string
  id?: string
  quote?: string
  shown?: string
  window?: AnchorWindow
}

export const maxLabels = 16
export const maxText = 200
export const maxEncoded = 1536

const goEscapedExtra: Record<string, number> = {
  "<": 5,
  ">": 5,
  "&": 5,
  "\u2028": 3,
  "\u2029": 3,
}

export function encodedBytes(anchor: object): number {
  const json = JSON.stringify(anchor)
  let extra = 0
  for (const char of json) extra += goEscapedExtra[char] ?? 0
  return new TextEncoder().encode(json).length + extra
}

const windowUnits: Record<string, string> = {
  s: "second",
  m: "minute",
  h: "hour",
  d: "day",
  w: "week",
}

function describeWindow(window: AnchorWindow, times: TimeStyle): string {
  const match = /^now-([1-9][0-9]*)([smhdw])$/.exec(window.from)
  if (match && window.to === "now") {
    const [, count, letter = ""] = match
    const unit = windowUnits[letter]
    return count === "1" ? `last ${unit}` : `last ${count} ${unit}s`
  }
  const instants = [window.from, window.to].every(
    (value) => !Number.isNaN(Date.parse(value))
  )
  return instants
    ? times.span(window.from, window.to)
    : `${window.from} to ${window.to}`
}

type TimeStyle = {
  at: (value: string) => string
  span: (from: string, to: string) => string
}

function fullTimes(zone: string | undefined): TimeStyle {
  const at = (value: string) => `${shownTime(value, zone)}${shownZone(zone)}`
  return { at, span: (from, to) => `${at(from)} to ${at(to)}` }
}

function shortTimes(zone: string | undefined): TimeStyle {
  return {
    at: (value) => `${shownTime(value, zone, "short")}${shownZone(zone)}`,
    span: (from, to) =>
      `${shownTimeSpan(from, to, zone, "short")}${shownZone(zone)}`,
  }
}

function sortedKeys(labels: Record<string, string>): string[] {
  return Object.keys(labels).sort()
}

const longId = /^[0-9a-f]{16,}$/i
const idPrefix = 8

function readableCells(labels: Record<string, string>): string {
  return sortedKeys(labels)
    .flatMap((key) => {
      const value = labels[key]
      return value === undefined ? [] : [value]
    })
    .filter((value) => value !== "" && value !== "Unset")
    .map((value) =>
      longId.test(value) ? `${value.slice(0, idPrefix)}\u2026` : value
    )
    .join(", ")
}

function inRow(row: string): string {
  return row === "" ? "" : ` in the row ${row}`
}

function labelPairs(labels: Record<string, string>): string {
  return sortedKeys(labels)
    .map((key) => `${key}=${labels[key]}`)
    .join(", ")
}

function ofSeries(anchor: Anchor): string {
  return anchor.series && Object.keys(anchor.series).length > 0
    ? ` of the series ${labelPairs(anchor.series)}`
    : ""
}

function looksLikeQuery(name: string): boolean {
  return /[({[]/.test(name)
}

function namedSeries(anchor: Anchor): Anchor {
  const names = anchor.series ? Object.keys(anchor.series) : []
  const [only] = names
  if (
    names.length !== 1 ||
    only !== "name" ||
    !looksLikeQuery(anchor.series?.name ?? "")
  )
    return anchor
  const withoutSeries = { ...anchor }
  delete withoutSeries.series
  return withoutSeries
}

function percent(value: number): string {
  return `${Math.round(value * 100)}%`
}

function subject(anchor: Anchor, times: TimeStyle): string {
  const from = anchor.from ? times.at(anchor.from) : ""
  const series = anchor.series ? labelPairs(anchor.series) : ""
  const row = anchor.row ? readableCells(anchor.row) : ""
  const quote = anchor.quote ?? ""
  switch (anchor.kind) {
    case "time":
      return `the moment ${from}`
    case "range":
      return `the range ${
        anchor.from && anchor.to ? times.span(anchor.from, anchor.to) : ""
      }`
    case "series": {
      const named = namedSeries(anchor).series
      return named ? `the series ${labelPairs(named)}` : "the series"
    }
    case "point": {
      const named = namedSeries(anchor).series
      return `the point at ${from}${named ? ` on the series ${labelPairs(named)}` : ""}`
    }
    case "row":
      return [`the row ${row}`.trim(), quote].filter(Boolean).join(", ")
    case "column":
      return `the column ${anchor.column}`
    case "cell":
      return `the cell ${anchor.column}${inRow(row)}`
    case "bar":
      return `the bar ${anchor.category}${ofSeries(anchor)}`
    case "segment":
      return `the segment ${anchor.category}${ofSeries(anchor)}`
    case "heat_cell":
      return `the heat cell ${anchor.category} at ${from}`
    case "slice":
      return `the slice ${anchor.category}`
    case "value":
      return `the value${ofSeries(namedSeries(anchor))}`
    case "log_line":
      return [
        ["the log line", quote && `"${quote}"`, from && `at ${from}`]
          .filter(Boolean)
          .join(" "),
        series && `in the series ${series}`,
      ]
        .filter(Boolean)
        .join(", ")
    case "span":
      return [`the span ${anchor.id}`, quote].filter(Boolean).join(", ")
    case "element":
      return `the element ${anchor.id}`
    case "text":
      return `the text "${quote}"`
    case "title":
      return "the title"
    case "variable":
      return `the variable ${anchor.id}`
    case "position":
      return `a spot at ${percent(anchor.pos.x)}, ${percent(anchor.pos.y)}`
  }
}

type AnchorParts = {
  subject: string
  shown: string | null
  window: string | null
}

function partsOf(anchor: Anchor, times: TimeStyle): AnchorParts {
  return {
    subject: subject(anchor, times),
    shown: anchor.shown ? anchor.shown : null,
    window: anchor.window ? describeWindow(anchor.window, times) : null,
  }
}

const leadingArticle = /^(the|a) /

export function chipParts(
  anchor: Anchor,
  zone: string | undefined
): AnchorParts {
  const parts = partsOf(anchor, shortTimes(zone))
  const subject =
    anchor.kind === "position"
      ? "spot"
      : parts.subject.replace(leadingArticle, "")
  return { ...parts, subject }
}

function sentence(parts: AnchorParts): string {
  const shown = parts.shown === null ? "" : ` (${parts.shown})`
  const window = parts.window === null ? "" : `, ${parts.window}`
  return `${parts.subject}${shown}${window}`
}

export function describeAnchor(
  anchor: Anchor,
  zone: string | undefined
): string {
  return sentence(partsOf(anchor, fullTimes(zone)))
}
