import { namedZone } from "@/lib/time"
import type { WakingEventType } from "@/settings/webhooks/event-types"

import { cronProblem, normalCron } from "./cron"
import type { CreateTrigger, CustomAgentTrigger } from "./triggers"

type Kind = CustomAgentTrigger["kind"]
type EventFilter = NonNullable<CustomAgentTrigger["event"]>
type RuleFilter = NonNullable<CustomAgentTrigger["rule"]>
type ScheduleFilter = NonNullable<CustomAgentTrigger["schedule"]>

export type ScopeKind =
  "any" | "dashboard" | "folder" | "observation" | "alert_rule"

export type TriggerFormState = {
  kind: Kind
  eventTypes: WakingEventType[]
  scopeKind: ScopeKind
  scopeId: string
  datasourceUid: string
  signal: RuleFilter["signal"]
  service: string
  comparison: RuleFilter["comparison"]
  threshold: string
  holdMinutes: string
  cron: string
  timeZone: string
  savedInterval: number | null
  cooldownMinutes: string
}

export const emptyTriggerForm: TriggerFormState = {
  kind: "event",
  eventTypes: [],
  scopeKind: "any",
  scopeId: "",
  datasourceUid: "",
  signal: "error_rate",
  service: "",
  comparison: "above",
  threshold: "",
  holdMinutes: "5",
  cron: "",
  timeZone: namedZone("browser"),
  savedInterval: null,
  cooldownMinutes: "",
}

const uuidPattern =
  /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i

function minutesText(seconds: number): string {
  return String(Math.round((seconds / 60) * 100) / 100)
}

function scopeOf(
  event: EventFilter
): Pick<TriggerFormState, "scopeKind" | "scopeId"> {
  if (typeof event.dashboard_id === "string") {
    return { scopeKind: "dashboard", scopeId: event.dashboard_id }
  }
  if (typeof event.folder_id === "string") {
    return { scopeKind: "folder", scopeId: event.folder_id }
  }
  if (typeof event.observation_id === "string") {
    return { scopeKind: "observation", scopeId: event.observation_id }
  }
  if (typeof event.alert_rule_id === "string") {
    return { scopeKind: "alert_rule", scopeId: event.alert_rule_id }
  }
  return { scopeKind: "any", scopeId: "" }
}

function minutes(text: string): number | null {
  const trimmed = text.trim()
  if (trimmed === "") return null
  const value = Number(trimmed)
  return Number.isFinite(value) ? value : null
}

function seconds(text: string): number | null {
  const value = minutes(text)
  return value === null ? null : Math.round(value * 60)
}

type Filter =
  { event: EventFilter } | { rule: RuleFilter } | { schedule: ScheduleFilter }

function eventFilter(form: TriggerFormState): EventFilter | string {
  if (form.eventTypes.length === 0) return "Pick at least one event type."
  if (form.scopeKind === "any") return { types: form.eventTypes }
  const id = form.scopeId.trim()
  if (!uuidPattern.test(id)) {
    if (form.scopeKind === "folder") return "Pick a folder."
    return form.scopeKind === "alert_rule"
      ? "Pick an alert rule."
      : `Paste the id of the ${form.scopeKind}, as it appears in its address.`
  }
  if (
    form.scopeKind === "alert_rule" &&
    form.eventTypes.some((type) => !type.startsWith("alert."))
  ) {
    return "An alert rule only opens and resolves alerts. Clear the other activity."
  }
  const scope = {
    dashboard: { dashboard_id: id },
    folder: { folder_id: id },
    observation: { observation_id: id },
    alert_rule: { alert_rule_id: id },
  }[form.scopeKind]
  return { types: form.eventTypes, ...scope }
}

function ruleFilter(form: TriggerFormState): RuleFilter | string {
  if (form.datasourceUid === "") return "Pick a datasource to read from."
  const service = form.service.trim()
  if (service === "") return "Name the service to watch."
  const threshold = minutes(form.threshold)
  if (threshold === null) return "Give the threshold as a number."
  const hold = seconds(form.holdMinutes)
  if (hold === null || hold < 0) {
    return "Give how long it must hold, in minutes, or 0."
  }
  return {
    datasource_uid: form.datasourceUid,
    signal: form.signal,
    service,
    comparison: form.comparison,
    threshold,
    hold_seconds: hold,
  }
}

export function scheduleOf(form: TriggerFormState): ScheduleFilter | string {
  const cron = normalCron(form.cron)
  if (cron === "" && form.savedInterval !== null) {
    return { interval_seconds: form.savedInterval }
  }
  return cronProblem(cron) ?? { cron, time_zone: form.timeZone }
}

function filterOf(form: TriggerFormState): Filter | string {
  if (form.kind === "event") {
    const event = eventFilter(form)
    return typeof event === "string" ? event : { event }
  }
  if (form.kind === "rule") {
    const rule = ruleFilter(form)
    return typeof rule === "string" ? rule : { rule }
  }
  const schedule = scheduleOf(form)
  return typeof schedule === "string" ? schedule : { schedule }
}

function cooldownOf(
  form: TriggerFormState
): { cooldown_seconds?: number } | string {
  const cooldown = seconds(form.cooldownMinutes)
  if (form.cooldownMinutes.trim() === "") return {}
  if (cooldown === null || cooldown < 0) {
    return "Give the quiet time in minutes, or leave it empty."
  }
  return { cooldown_seconds: cooldown }
}

export function createTriggerBody(
  form: TriggerFormState
): { body: CreateTrigger } | { problem: string } {
  const filter = filterOf(form)
  if (typeof filter === "string") return { problem: filter }
  const cooldown = cooldownOf(form)
  if (typeof cooldown === "string") return { problem: cooldown }
  return { body: { kind: form.kind, ...filter, ...cooldown } }
}

export function triggerFormOfDraft(trigger: CreateTrigger): TriggerFormState {
  return {
    ...emptyTriggerForm,
    kind: trigger.kind,
    ...(trigger.cooldown_seconds === undefined
      ? {}
      : { cooldownMinutes: minutesText(trigger.cooldown_seconds) }),
    ...(trigger.event === undefined
      ? {}
      : { eventTypes: trigger.event.types, ...scopeOf(trigger.event) }),
    ...(trigger.rule === undefined
      ? {}
      : {
          datasourceUid: trigger.rule.datasource_uid,
          signal: trigger.rule.signal,
          service: trigger.rule.service,
          comparison: trigger.rule.comparison,
          threshold: String(trigger.rule.threshold),
          holdMinutes: minutesText(trigger.rule.hold_seconds ?? 0),
        }),
    ...(trigger.schedule === undefined
      ? {}
      : "cron" in trigger.schedule
        ? { cron: trigger.schedule.cron, timeZone: trigger.schedule.time_zone }
        : { savedInterval: trigger.schedule.interval_seconds }),
  }
}
