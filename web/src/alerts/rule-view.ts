import type { components } from "@/api/schema.gen"
import type { StatusTone } from "@/components/status-label"
import {
  durationText,
  ruleStateText,
  ruleStateTone,
  signalText,
  signalUnit,
} from "@/studio/trigger-text"

export type AlertRule = components["schemas"]["AlertRule"]
type RuleCreate = components["schemas"]["AlertRuleCreate"]
type RuleUpdate = components["schemas"]["AlertRuleUpdate"]
type SignalSource = components["schemas"]["AlertRuleSignalSource"]

export type RuleSave =
  { id?: undefined; body: RuleCreate } | { id: string; body: RuleUpdate }

export type RuleForm = {
  name: string
  kind: AlertRule["kind"]
  datasourceUid: string
  signal: SignalSource["signal"]
  service: string
  dashboardId: string
  panelId: string
  comparison: AlertRule["comparison"]
  threshold: string
  holdMinutes: string
  severity: string
  active: boolean
}

export const emptyRule: RuleForm = {
  name: "",
  kind: "service_signal",
  datasourceUid: "",
  signal: "error_rate",
  service: "",
  dashboardId: "",
  panelId: "",
  comparison: "above",
  threshold: "",
  holdMinutes: "5",
  severity: "",
  active: true,
}

export function formOfRule(rule: AlertRule): RuleForm {
  return {
    ...emptyRule,
    name: rule.name,
    kind: rule.kind,
    ...("signal" in rule.source ? { signal: rule.source.signal } : {}),
    comparison: rule.comparison,
    threshold: String(rule.threshold),
    holdMinutes: String(rule.hold_seconds / 60),
    severity: rule.severity ?? "",
    active: rule.state === "active",
  }
}

function numberOf(text: string): number | null {
  const value = Number(text.trim())
  return text.trim() === "" || !Number.isFinite(value) ? null : value
}

function sourceOf(form: RuleForm): RuleCreate["source"] | string {
  if (form.kind === "panel") {
    return form.panelId === ""
      ? "Pick a dashboard and a panel."
      : { dashboard_id: form.dashboardId, panel_id: form.panelId }
  }
  if (form.datasourceUid === "") return "Pick a datasource to read from."
  const service = form.service.trim()
  if (service === "" && form.comparison === "below") {
    return "Name the service. Only a rule for values above its threshold can watch every service."
  }
  return {
    datasource_uid: form.datasourceUid,
    signal: form.signal,
    ...(service === "" ? {} : { service }),
  }
}

export function saveOfForm(
  form: RuleForm,
  rule: AlertRule | null
): RuleSave | string {
  const name = form.name.trim()
  if (name === "") return "Give the rule a name."
  const source = rule === null ? sourceOf(form) : rule.source
  if (typeof source === "string") return source
  const threshold = numberOf(form.threshold)
  if (threshold === null) return "Give the threshold as a number."
  const hold = numberOf(form.holdMinutes)
  if (hold === null || hold < 0 || hold > 360) {
    return "Give how long it must hold, in minutes from 0 to 360."
  }
  const body = {
    name,
    threshold,
    hold_seconds: Math.round(hold * 60),
    severity: form.severity.trim(),
  }
  const { comparison } = form
  if (rule === null) {
    return { body: { ...body, comparison, kind: form.kind, source } }
  }
  return {
    id: rule.id,
    body: {
      ...body,
      ...(comparison === rule.comparison ? {} : { comparison }),
      state: form.active ? "active" : "paused",
    },
  }
}

export function watchedText({ source }: Pick<AlertRule, "source">): string {
  if (!("signal" in source)) return "Dashboard panel"
  return `${signalText[source.signal]} of ${source.service ?? "every service"}`
}

export function conditionText(rule: AlertRule): string {
  const unit = "signal" in rule.source ? signalUnit[rule.source.signal] : ""
  const hold =
    rule.hold_seconds === 0 ? "" : ` for ${durationText(rule.hold_seconds)}`
  return `${rule.comparison} ${rule.threshold}${unit}${hold}`
}

export function ruleStatus(rule: Pick<AlertRule, "state" | "status">): {
  tone: StatusTone
  label: string
} {
  if (rule.state === "paused") return { tone: "none", label: "Paused" }
  return { tone: ruleStateTone[rule.status], label: ruleStateText[rule.status] }
}

export const problemTexts: Record<NonNullable<AlertRule["problem"]>, string> = {
  source_unreadable:
    "What it watches was deleted or is no longer open to everyone.",
  read_failed: "The last read failed. It tries again at the next check.",
  too_many_series:
    "It reads too many series. Watch one service, or a panel with fewer.",
  duplicate_series:
    "Several rows have the same labels, so it can't tell them apart.",
}
