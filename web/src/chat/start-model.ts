import type { SignalParams } from "@/api/keys"
import type { components } from "@/api/schema.gen"

import { asOfText, signalWindowOf, type ScopeDraft } from "@/scope/scope"

type SignalMove = components["schemas"]["SignalMove"]
type Scope = components["schemas"]["Scope"]
type RunState = components["schemas"]["RunState"]
type Suggested =
  components["schemas"]["SuggestedQuestions"]["suggestions"][number]

const minutesPer = { m: 1, h: 60, d: 1440 } as const
const shortestMinutes = 5
const longestMinutes = 1440

function signalWindow(
  draft: Pick<ScopeDraft, "from" | "to" | "asOf">,
  admin: boolean
): string | null {
  if (draft.asOf !== null && !admin) return null
  const window = signalWindowOf(draft)
  if (window === undefined) return null
  const unit = window.slice(-1)
  if (unit !== "m" && unit !== "h" && unit !== "d") return null
  const minutes = Number(window.slice(0, -1)) * minutesPer[unit]
  return minutes >= shortestMinutes && minutes <= longestMinutes ? window : null
}

export function signalReadOf(
  draft: ScopeDraft,
  admin: boolean
): SignalParams | null {
  const window = signalWindow(draft, admin)
  if (window === null) return null
  return {
    window,
    services: draft.services,
    datasources: draft.datasourceUids,
    tz: draft.timeZone,
    ...(draft.asOf === null ? {} : { asOf: draft.asOf }),
  }
}

export function suggestedCaption(
  draft: Pick<ScopeDraft, "asOf" | "timeZone">
): string {
  return draft.asOf === null
    ? "Built from the services and signals it found"
    : `Built from what the data held as of ${asOfText(draft.asOf, draft.timeZone)}`
}

function clockText(iso: string, zone: string): string {
  return new Intl.DateTimeFormat("en-GB", {
    hour: "2-digit",
    minute: "2-digit",
    hourCycle: "h23",
    timeZone: zone,
  }).format(new Date(iso))
}

export function movePrompts(
  move: Pick<SignalMove, "service" | "label" | "change" | "since">,
  zone: string
): { investigate: string; ask: string } {
  const since =
    move.since === undefined ? "" : ` since ${clockText(move.since, zone)}`
  const investigate =
    move.change === "new"
      ? `Why did ${move.service} start reporting ${move.label}${since}?`
      : `Why is ${move.service} ${move.label} ${move.change}${since}?`
  return {
    investigate,
    ask: `How did ${move.service} ${move.label} change against the window before?`,
  }
}

export type MoveSpark = {
  points: [number, number][]
  since: number | null
}

export function moveSpark(
  move: Pick<SignalMove, "points" | "since">
): MoveSpark | null {
  const points = (move.points ?? []).flatMap((point): [number, number][] => {
    const at = Date.parse(point.at)
    return Number.isNaN(at) ? [] : [[at, point.value]]
  })
  const first = points[0]?.[0]
  const last = points.at(-1)?.[0]
  if (first === undefined || last === undefined || last <= first) return null
  const since = move.since === undefined ? NaN : Date.parse(move.since)
  return {
    points,
    since:
      since >= first && since <= last ? (since - first) / (last - first) : null,
  }
}

export function followUpQuestions(
  suggestions: readonly Pick<Suggested, "kind" | "text">[]
): { label: string; prompt: string }[] {
  return suggestions
    .filter((suggestion) => suggestion.kind === "ask")
    .map((suggestion) => ({ label: suggestion.text, prompt: suggestion.text }))
}

export type SuggestionStart =
  | { kind: "ask" | "investigate"; prompt: string }
  | { kind: "revise"; prompt: string; dashboardId: string }

export function suggestionStart(suggestion: Suggested): SuggestionStart {
  if (suggestion.kind === "revise") {
    return suggestion.dashboard === undefined
      ? { kind: "ask", prompt: suggestion.text }
      : {
          kind: "revise",
          prompt: suggestion.text,
          dashboardId: suggestion.dashboard.id,
        }
  }
  return { kind: suggestion.kind, prompt: suggestion.text }
}

const unitWords = {
  m: ["minute", "minutes"],
  h: ["hour", "hours"],
  d: ["day", "days"],
} as const

function lengthWords(window: string): string {
  const unit = window.slice(-1)
  const count = Number(window.slice(0, -1))
  if (unit !== "m" && unit !== "h" && unit !== "d") return window
  const [one, many] = unitWords[unit]
  return count === 1 ? one : `${count} ${many}`
}

function durationWords(seconds: number): string {
  if (seconds % 3600 === 0) return lengthWords(`${seconds / 3600}h`)
  if (seconds % 60 === 0) return lengthWords(`${seconds / 60}m`)
  return `${seconds} seconds`
}

function listWords(items: readonly string[]): string {
  if (items.length < 2) return items.join("")
  return `${items.slice(0, -1).join(", ")} and ${items.at(-1) ?? ""}`
}

export function changedCaption(
  draft: Pick<ScopeDraft, "from" | "to" | "timeZone" | "asOf">,
  read: readonly string[],
  refreshSeconds: number
): string {
  const window = signalWindowOf(draft) ?? ""
  const span =
    draft.asOf === null
      ? `in the last ${window}`
      : `in the ${window} before ${asOfText(draft.asOf, draft.timeZone)}`
  const moves = `The biggest moves ${span}, against the ${lengthWords(window)} before.`
  if (read.length === 0) return moves
  const every =
    draft.asOf === null ? ` every ${durationWords(refreshSeconds)}` : ""
  return `${moves} Read from ${listWords(read)}${every}.`
}

function refreshWords(seconds: number): string {
  if (seconds % 3600 === 0) return `${seconds / 3600} h`
  if (seconds % 60 === 0) return `${seconds / 60} min`
  return `${seconds} s`
}

function countedLength(window: string): string {
  const unit = window.slice(-1)
  const count = Number(window.slice(0, -1))
  if (unit !== "m" && unit !== "h" && unit !== "d") return window
  const [one, many] = unitWords[unit]
  return `${count} ${count === 1 ? one : many}`
}

export function signalCaption(
  draft: Pick<ScopeDraft, "from" | "to" | "timeZone" | "asOf">,
  read: readonly string[],
  refreshSeconds: number
): string {
  const window = signalWindowOf(draft)
  const length = window === undefined ? "window" : countedLength(window)
  const span =
    draft.asOf === null
      ? `Last ${length}`
      : `${length} before ${asOfText(draft.asOf, draft.timeZone)}`
  const from = read.length === 0 ? "" : ` from ${read.join(", ")}`
  const refresh =
    draft.asOf === null
      ? ` Refreshes every ${refreshWords(refreshSeconds)}.`
      : ""
  return `${span}${from}.${refresh}`
}

export type MoveTone = "critical" | "warning" | "none"

export function moveTone(
  move: Pick<SignalMove, "measure" | "direction">
): MoveTone {
  if (move.measure === "errors_per_minute") {
    return move.direction === "up" ? "critical" : "none"
  }
  if (move.measure === "p95_latency_ms") {
    return move.direction === "up" ? "warning" : "none"
  }
  return move.direction === "down" ? "warning" : "none"
}

const namedServices = 3

export function scopePlaceholder(
  draft: Pick<ScopeDraft, "from" | "to" | "timeZone" | "asOf" | "services">,
  compact: boolean
): string {
  const window = signalWindowOf(draft)
  const asOf =
    draft.asOf === null ? "" : ` as of ${asOfText(draft.asOf, draft.timeZone)}`
  const span =
    window === undefined ? "this window" : `the last ${window}${asOf}`
  const services = compact ? [] : draft.services
  if (services.length === 0) return `Ask about ${span}`
  const shown = services.slice(0, namedServices)
  const more = services.length - shown.length
  const names =
    more === 0 ? listWords(shown) : `${shown.join(", ")} and ${more} more`
  return `Ask about ${names} in ${span}`
}

export type ChatKind = "ask" | "investigate" | "dashboard"

export function chatKind(chat: {
  dashboard_id: string | null
  last_turn: { investigation: boolean } | null
}): ChatKind {
  if (chat.last_turn?.investigation === true) return "investigate"
  return chat.dashboard_id === null ? "ask" : "dashboard"
}

export function chatStatus(
  state: RunState,
  kind: ChatKind
): {
  word:
    "Answered" | "Done" | "Running" | "Waiting on you" | "Stopped" | "Failed"
  tone: "ok" | "running" | "warning" | "critical"
} {
  switch (state) {
    case "queued":
    case "running":
    case "canceling":
      return { word: "Running", tone: "running" }
    case "input_required":
      return { word: "Waiting on you", tone: "warning" }
    case "succeeded":
      return { word: kind === "dashboard" ? "Done" : "Answered", tone: "ok" }
    case "failed":
      return { word: "Failed", tone: "critical" }
    case "canceled":
      return { word: "Stopped", tone: "warning" }
  }
}

const relativeLength = /^now-([1-9][0-9]*[mhd])$/

function instantMs(value: string): number {
  return /^[0-9]+$/.test(value) ? Number(value) : Date.parse(value)
}

function compactLength(ms: number): string {
  const minutes = Math.round(ms / 60_000)
  if (minutes % 1440 === 0) return `${minutes / 1440}d`
  if (minutes % 60 === 0) return `${minutes / 60}h`
  return `${minutes}m`
}

function dayKey(at: Date, zone: string): string {
  return new Intl.DateTimeFormat("en-CA", {
    timeZone: zone,
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
  }).format(at)
}

function dayAndClock(ms: number, zone: string, now: number): string {
  const at = new Date(ms)
  const clock = clockText(at.toISOString(), zone)
  if (dayKey(at, zone) === dayKey(new Date(now), zone)) return clock
  const day = new Intl.DateTimeFormat("en-GB", {
    timeZone: zone,
    day: "numeric",
    month: "short",
  }).format(at)
  return `${day} ${clock}`
}

export function chatWindow(
  scope: Pick<Scope, "from" | "to" | "time_zone" | "as_of"> | null,
  now: number = Date.now()
): string | null {
  if (scope === null || scope.from === null || scope.to === null) return null
  const zone = scope.time_zone ?? "UTC"
  const relative = scope.to === "now" ? relativeLength.exec(scope.from) : null
  if (relative !== null) {
    const length = relative[1] ?? ""
    if (scope.as_of === null) return length
    const asOf = Date.parse(scope.as_of)
    return Number.isNaN(asOf)
      ? length
      : `${length} · ${dayAndClock(asOf, zone, now)}`
  }
  const from = instantMs(scope.from)
  const to = instantMs(scope.to)
  if (Number.isNaN(from) || Number.isNaN(to) || to <= from) return null
  return `${compactLength(to - from)} · ${dayAndClock(to, zone, now)}`
}
