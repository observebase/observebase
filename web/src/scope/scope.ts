import type { components } from "@/api/schema.gen"
import { otherZone } from "@/lib/shown-time"
import {
  browserZoneName,
  describeRange,
  isTimeValue,
  readTimeInput,
  resolveTime,
} from "@/lib/time"

type Scope = components["schemas"]["Scope"]
type ScopeInput = components["schemas"]["ScopeInput"]
type DatasourceStatus = components["schemas"]["DatasourceStatus"]

export type ScopeDraft = {
  from: string
  to: string
  timeZone: string
  asOf: string | null
  datasourceUids: string[]
  services: string[]
}

const defaultWindow = { from: "now-1h", to: "now" } as const

export function draftOf(
  scope: Scope | null | undefined,
  browserZone: string
): ScopeDraft {
  if (scope == null) {
    return {
      ...defaultWindow,
      timeZone: browserZone,
      asOf: null,
      datasourceUids: [],
      services: [],
    }
  }
  return {
    from: scope.from ?? defaultWindow.from,
    to: scope.to ?? defaultWindow.to,
    timeZone: scope.time_zone ?? "UTC",
    asOf: scope.as_of,
    datasourceUids: scope.datasource_uids,
    services: scope.services,
  }
}

export function scopeInputOf(draft: ScopeDraft): ScopeInput {
  return {
    from: draft.from,
    to: draft.to,
    time_zone: draft.timeZone,
    ...(draft.asOf === null ? {} : { as_of: draft.asOf }),
    ...(draft.datasourceUids.length === 0
      ? {}
      : { datasource_uids: draft.datasourceUids }),
    ...(draft.services.length === 0 ? {} : { services: draft.services }),
  }
}

const relativeWindow = /^now-([1-9][0-9]*[mhd])$/

export function signalWindowOf(
  draft: Pick<ScopeDraft, "from" | "to">
): string | undefined {
  if (draft.to !== "now") return undefined
  return relativeWindow.exec(draft.from)?.[1]
}

function windowText(
  draft: Pick<ScopeDraft, "from" | "to" | "timeZone">
): string {
  return describeRange(draft.from, draft.to, undefined, draft.timeZone)
}

export type Health = {
  word: string
  tone: "ok" | "warning" | "critical" | "none"
}

export function healthOf(
  datasource: Pick<DatasourceStatus, "health_state" | "slow" | "failure_kind">
): Health {
  const state = datasource.health_state
  if (state === "healthy") {
    return datasource.slow === true
      ? { word: "slow", tone: "warning" }
      : { word: "healthy", tone: "ok" }
  }
  if (state === "failing" || state === "rechecking") {
    return datasource.failure_kind === "transient"
      ? { word: "unreachable", tone: "critical" }
      : { word: "failing", tone: "critical" }
  }
  return { word: "unchecked", tone: "none" }
}

export function datasourcesInScope<T extends { uid: string }>(
  draft: Pick<ScopeDraft, "datasourceUids">,
  all: readonly T[]
): T[] {
  if (draft.datasourceUids.length === 0) return [...all]
  const uids = new Set(draft.datasourceUids)
  return all.filter((datasource) => uids.has(datasource.uid))
}

function isHealthy(
  datasource: Pick<DatasourceStatus, "health_state" | "slow">
): boolean {
  return datasource.health_state === "healthy" && datasource.slow !== true
}

export function healthyOfText(
  inScope: readonly Pick<DatasourceStatus, "health_state" | "slow">[]
): string {
  return `${inScope.filter(isHealthy).length} of ${inScope.length}`
}

export function unhealthyText(
  inScope: readonly Pick<
    DatasourceStatus,
    "name" | "health_state" | "slow" | "failure_kind"
  >[]
): string | null {
  const down = inScope.flatMap((datasource) => {
    const health = healthOf(datasource)
    return health.tone === "critical"
      ? [`${datasource.name} ${health.word}`]
      : []
  })
  return down.length === 0 ? null : down.join(" · ")
}

export function servicesText(services: readonly string[]): string {
  const [first, second] = services
  if (first === undefined) return "All services"
  if (second === undefined) return first
  if (services.length === 2) return `${first}, ${second}`
  return `${first} +${services.length - 1}`
}

export function datasourcesText(count: number, total: number): string {
  if (count === total) {
    return count === 1 ? "1 datasource" : `${count} datasources`
  }
  return `${count} of ${total} datasources`
}

function instantOf(value: string): Date {
  return /^[0-9]+$/.test(value) ? new Date(Number(value)) : new Date(value)
}

type Clock = { day: string; time: string }

function clockOf(at: Date, zone: string): Clock {
  const parts = new Intl.DateTimeFormat("en-GB", {
    timeZone: zone,
    day: "numeric",
    month: "short",
    hour: "2-digit",
    minute: "2-digit",
    hourCycle: "h23",
  }).formatToParts(at)
  const part = (type: Intl.DateTimeFormatPartTypes) =>
    parts.find((item) => item.type === type)?.value ?? ""
  return {
    day: `${part("day")} ${part("month")}`,
    time: `${part("hour")}:${part("minute")}`,
  }
}

export function asOfShort(asOf: string, zone: string): string {
  const at = instantOf(asOf)
  if (Number.isNaN(at.getTime())) return asOf
  const clock = clockOf(at, zone)
  return `${clock.day} ${clock.time}`
}

export function asOfText(asOf: string, zone: string): string {
  const at = instantOf(asOf)
  if (Number.isNaN(at.getTime())) return asOf
  return `${asOfShort(asOf, zone)} ${browserZoneName(at, zone)}`
}

export function replayText(asOf: string, zone: string): string {
  return `Replaying as of ${asOfText(asOf, zone)}. Every query reads data up to that moment; nothing after it exists for this chat.`
}

function referenceOf(draft: Pick<ScopeDraft, "asOf">, now: number): number {
  if (draft.asOf === null) return now
  const at = instantOf(draft.asOf).getTime()
  return Number.isNaN(at) ? now : at
}

export function windowClock(
  draft: Pick<ScopeDraft, "from" | "to" | "timeZone" | "asOf">,
  now: number = Date.now()
): string {
  const reference = referenceOf(draft, now)
  const options = { zone: draft.timeZone }
  const start = resolveTime(draft.from, reference, false, options)
  const end = resolveTime(draft.to, reference, true, options)
  if (Number.isNaN(start) || Number.isNaN(end)) return windowText(draft)
  const today = clockOf(new Date(reference), draft.timeZone).day
  const from = clockOf(new Date(start), draft.timeZone)
  const to = clockOf(new Date(end), draft.timeZone)
  const startText = from.day === today ? from.time : `${from.day} ${from.time}`
  const endText =
    to.day === today || to.day === from.day ? to.time : `${to.day} ${to.time}`
  const zone = otherZone(draft.timeZone)
  const zoneText =
    zone === undefined ? "" : ` ${browserZoneName(new Date(end), zone)}`
  return `${startText} to ${endText}${zoneText}`
}

const shortRelative = /^now-([1-9][0-9]*)([mhd])$/

export function windowLabel(
  draft: Pick<ScopeDraft, "from" | "to" | "timeZone" | "asOf">
): string | null {
  if (draft.asOf !== null) {
    return `As of ${asOfShort(draft.asOf, draft.timeZone)}`
  }
  if (!draft.from.startsWith("now") || !draft.to.startsWith("now")) return null
  const short = draft.to === "now" ? shortRelative.exec(draft.from) : null
  return short === null ? windowText(draft) : `Last ${short[1]}${short[2]}`
}

export function readAsOf(
  input: string,
  zone: string,
  now: number = Date.now()
): { value: string } | { problem: string } {
  const text = input.trim()
  if (text === "" || (isTimeValue(text) && text.startsWith("now"))) {
    return { problem: "Enter a date and time, like 2026-11-14 09:00." }
  }
  const read = readTimeInput(text, zone)
  if (read.value === undefined) return { problem: read.problem }
  const ms = instantOf(read.value).getTime()
  if (!(ms < now)) return { problem: "Pick a time in the past." }
  return { value: String(ms) }
}

export function toggled(list: readonly string[], item: string): string[] {
  return list.includes(item)
    ? list.filter((existing) => existing !== item)
    : [...list, item]
}

export function turnScopeOf(draft: ScopeDraft): {
  from: string
  to: string
  timeZone: string
  asOf?: string
  datasourceUids: string[]
  services: string[]
} {
  return {
    from: draft.from,
    to: draft.to,
    timeZone: draft.timeZone,
    ...(draft.asOf === null ? {} : { asOf: draft.asOf }),
    datasourceUids: draft.datasourceUids,
    services: draft.services,
  }
}
