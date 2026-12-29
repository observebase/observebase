import type { StatusTone } from "@/components/status-label"
import { eventTypeSummary } from "@/settings/webhooks/event-types"

import { cronWords } from "./cron"
import type { CustomAgentTrigger } from "./triggers"

type Kind = CustomAgentTrigger["kind"]
type RuleFilter = NonNullable<CustomAgentTrigger["rule"]>
type EventFilter = NonNullable<CustomAgentTrigger["event"]>
type ScheduleFilter = NonNullable<CustomAgentTrigger["schedule"]>

export type TriggerShape = {
  kind: Kind
  event?: EventFilter | null | undefined
  rule?: RuleFilter | null | undefined
  schedule?: ScheduleFilter | null | undefined
}
type RuleState = NonNullable<CustomAgentTrigger["rule_status"]>["state"]

export const kindText: Record<Kind, string> = {
  event: "Event",
  rule: "Rule",
  schedule: "Schedule",
}

export const signalText: Record<RuleFilter["signal"], string> = {
  error_rate: "Error rate",
  p95_latency_ms: "p95 latency",
  request_rate: "Request rate",
}

export const signalUnit: Record<RuleFilter["signal"], string> = {
  error_rate: "%",
  p95_latency_ms: " ms",
  request_rate: " requests a second",
}

export const ruleStateText: Record<RuleState, string> = {
  ok: "OK",
  pending: "Pending",
  firing: "Firing",
  no_data: "No data",
  error: "Cannot read",
}

export const ruleStateTone: Record<RuleState, StatusTone> = {
  ok: "ok",
  pending: "warning",
  firing: "critical",
  no_data: "none",
  error: "warning",
}

function plural(count: number, word: string): string {
  return `${count} ${word}${count === 1 ? "" : "s"}`
}

export function durationText(seconds: number): string {
  if (seconds >= 86400 && seconds % 86400 === 0) {
    return plural(seconds / 86400, "day")
  }
  if (seconds >= 3600 && seconds % 3600 === 0) {
    return plural(seconds / 3600, "hour")
  }
  if (seconds >= 60 && seconds % 60 === 0) {
    return plural(seconds / 60, "minute")
  }
  return plural(seconds, "second")
}

function ruleSentence(rule: RuleFilter): string {
  const hold =
    rule.hold_seconds === undefined || rule.hold_seconds === 0
      ? ""
      : ` for ${durationText(rule.hold_seconds)}`
  return `${signalText[rule.signal]} of ${rule.service} ${rule.comparison} ${rule.threshold}${signalUnit[rule.signal]}${hold}`
}

export function scheduleSentence(schedule: ScheduleFilter): string {
  return "cron" in schedule
    ? cronWords(schedule.cron, schedule.time_zone)
    : `Every ${durationText(schedule.interval_seconds).replace(/^1 /, "")}`
}

function scopeText(
  event: EventFilter,
  folderTitle: (id: string) => string
): string {
  if (typeof event.dashboard_id === "string") return " on one dashboard"
  if (typeof event.observation_id === "string") return " on one observation"
  if (typeof event.folder_id === "string")
    return ` in ${folderTitle(event.folder_id)}`
  if (typeof event.alert_rule_id === "string") return " by one alert rule"
  return ""
}

export function triggerSentence(
  trigger: TriggerShape,
  folderTitle: (id: string) => string
): string {
  const { rule, schedule, event } = trigger
  if (trigger.kind === "rule" && rule !== null && rule !== undefined) {
    return ruleSentence(rule)
  }
  if (
    trigger.kind === "schedule" &&
    schedule !== null &&
    schedule !== undefined
  ) {
    return scheduleSentence(schedule)
  }
  if (event !== null && event !== undefined) {
    return `${eventTypeSummary(event.types)}${scopeText(event, folderTitle)}`
  }
  return kindText[trigger.kind]
}

export function quietText(seconds: number): string {
  return seconds === 0
    ? "wakes every time it matches"
    : `quiet ${durationText(seconds)} after a wake`
}
