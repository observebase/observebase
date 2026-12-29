import type { components } from "@/api/schema.gen"
import { otherZone } from "@/lib/shown-time"
import { browserZoneName } from "@/lib/time"

type AgentRequest = components["schemas"]["AgentRequest"]
type AgentUsage = components["schemas"]["AgentUsage"]
type Stage = NonNullable<AgentUsage["stage"]>
type NotChecked = components["schemas"]["FindingNotChecked"]

export type RunKind = "Ask" | "Investigate" | "Revise" | "Build"

export function runKindOf(
  request: Pick<AgentRequest, "result_kind" | "intent" | "base_version"> & {
    kind?: AgentRequest["kind"] | undefined
    proposal_id?: string | null | undefined
    build?: AgentRequest["build"] | undefined
  }
): RunKind {
  if (request.kind === "investigate") return "Investigate"
  if (request.result_kind === "answer" || request.result_kind === "observation")
    return "Ask"
  if (request.proposal_id != null || request.result_kind === "proposal")
    return "Revise"
  if (
    request.build != null ||
    request.result_kind === "version" ||
    request.result_kind === "partial_version"
  )
    return "Build"
  if (request.intent === "ask") return "Ask"
  return request.base_version === null ? "Build" : "Revise"
}

export type RunStateView = {
  word: string
  tone: "ok" | "warning" | "critical" | "running" | "none"
}

const stageWords: Record<Stage, string> = {
  orient: "Orienting",
  hypothesize: "Hypothesizing",
  test: "Testing",
  conclude: "Concluding",
}

const succeededWords: Record<RunKind, string> = {
  Ask: "Answered",
  Investigate: "Concluded",
  Revise: "Proposal ready",
  Build: "Saved",
}

const partialReasons: readonly NotChecked["reason"][] = [
  "unreachable",
  "no_access",
  "timed_out",
]

export function isPartialAnswer(
  finding: { not_checked?: readonly NotChecked[] | undefined } | null
): boolean {
  return (
    finding?.not_checked?.some((item) =>
      partialReasons.includes(item.reason)
    ) ?? false
  )
}

type Waiting = {
  waits_until?: string | null | undefined
  assigned_to?: AgentRequest["assigned_to"] | undefined
}

function waitingText(request: Waiting): string | null {
  return request.waits_until == null
    ? null
    : `Waiting for ${request.assigned_to?.name ?? "its agent"}`
}

export function runStateOf(
  request: Pick<AgentRequest, "status" | "state" | "failure_code"> &
    Waiting & {
      queue_position?: number | null | undefined
      usage?: Pick<AgentUsage, "stage"> | null | undefined
    },
  kind: RunKind,
  finding: Parameters<typeof isPartialAnswer>[0] = null
): RunStateView {
  if (request.state === "canceling")
    return { word: "Stopping", tone: "running" }
  switch (request.status) {
    case "queued":
      return { word: waitingText(request) ?? "Queued", tone: "running" }
    case "running": {
      const stage = request.usage?.stage
      return {
        word:
          kind === "Investigate" && stage !== undefined
            ? stageWords[stage]
            : "Running",
        tone: "running",
      }
    }
    case "succeeded":
      return isPartialAnswer(finding)
        ? { word: "Partial answer", tone: "warning" }
        : { word: succeededWords[kind], tone: "ok" }
    case "failed":
      switch (request.failure_code) {
        case "canceled":
          return { word: "Stopped", tone: "none" }
        case "call_ceiling":
          return { word: "Stopped at the ceiling", tone: "warning" }
        case "nothing_new":
          return { word: "Stopped, nothing new", tone: "warning" }
        case "model_call_limit":
        case "budget_exhausted":
          return { word: "Stopped at the limit", tone: "warning" }
        case "daily_spend_limit":
        case "daily_run_limit":
          return { word: "Not started", tone: "warning" }
        default:
          return { word: "Run failed", tone: "critical" }
      }
  }
}

export const stages: readonly { id: Stage; label: string }[] = [
  { id: "orient", label: "Orient" },
  { id: "hypothesize", label: "Hypothesize" },
  { id: "test", label: "Test" },
  { id: "conclude", label: "Conclude" },
]

export type StageMark = "done" | "current" | "todo"

export function stageMarks(
  stage: Stage | undefined,
  finished: boolean
): StageMark[] {
  const at = stages.findIndex((item) => item.id === stage)
  return stages.map((_, index) => {
    if (finished && stage === "conclude") return "done"
    if (at < 0) return index === 0 && !finished ? "current" : "todo"
    if (index < at) return "done"
    return index === at ? "current" : "todo"
  })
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

type Clock = { year: number; month: number; day: number; time: string }

function clockIn(at: Date, zone: string | undefined): Clock {
  const parts = new Intl.DateTimeFormat("en-US", {
    timeZone: zone,
    year: "numeric",
    month: "numeric",
    day: "numeric",
    hour: "2-digit",
    minute: "2-digit",
    hourCycle: "h23",
  }).formatToParts(at)
  const part = (type: Intl.DateTimeFormatPartTypes) =>
    parts.find((item) => item.type === type)?.value ?? ""
  return {
    year: Number(part("year")),
    month: Number(part("month")),
    day: Number(part("day")),
    time: `${part("hour")}:${part("minute")}`,
  }
}

function sameDay(a: Clock, b: Clock): boolean {
  return a.year === b.year && a.month === b.month && a.day === b.day
}

function dayText(at: Clock, today: Clock): string {
  const day = `${at.day} ${monthNames[at.month - 1] ?? ""}`
  return at.year === today.year ? day : `${day} ${at.year}`
}

function knownZone(zone: string | null | undefined): string | undefined {
  if (zone == null || zone === "") return undefined
  try {
    new Intl.DateTimeFormat("en-US", { timeZone: zone })
    return zone
  } catch {
    return undefined
  }
}

export function windowText(
  request: Pick<AgentRequest, "from" | "to" | "as_of"> & {
    scope?: Pick<components["schemas"]["Scope"], "time_zone"> | null
  },
  now: Date = new Date()
): string | null {
  const zone = knownZone(request.scope?.time_zone)
  const today = clockIn(now, zone)
  if (request.as_of !== null) {
    const at = new Date(request.as_of)
    if (Number.isNaN(at.getTime())) return null
    const clock = clockIn(at, zone)
    return `as of ${dayText(clock, today)} ${clock.time}`
  }
  if (request.from === null || request.to === null) return null
  const from = new Date(request.from)
  const to = new Date(request.to)
  if (Number.isNaN(from.getTime()) || Number.isNaN(to.getTime())) return null
  const start = clockIn(from, zone)
  const end = clockIn(to, zone)
  const shown = otherZone(zone)
  const name = shown === undefined ? "" : ` ${browserZoneName(to, shown)}`
  if (sameDay(start, end)) {
    const times = `${start.time} to ${end.time}${name}`
    return sameDay(start, today) ? times : `${dayText(start, today)} ${times}`
  }
  return `${dayText(start, today)} ${start.time} to ${dayText(end, today)} ${end.time}${name}`
}

export function runMetaText(parts: {
  steps: number | null
  running: boolean
  took?: string | undefined
  cost?: string | undefined
  window?: string | null | undefined
}): string {
  if (parts.steps === 0 && !parts.running) return "0 steps"
  const items = [
    parts.steps === null
      ? undefined
      : parts.running
        ? `step ${parts.steps + 1}`
        : `${parts.steps} ${parts.steps === 1 ? "step" : "steps"}`,
    parts.took,
    parts.cost === undefined
      ? undefined
      : parts.running
        ? `${parts.cost} so far`
        : parts.cost,
    parts.window ?? undefined,
  ]
  return items.filter((item) => item !== undefined).join(" · ")
}

export function queryResultText(
  query: Pick<
    components["schemas"]["AgentStepQuery"],
    "rows" | "series" | "points" | "empty"
  >
): string {
  if (query.empty) return "no data"
  if (query.rows > 0)
    return `${query.rows} ${query.rows === 1 ? "row" : "rows"}`
  if (query.series > 0) {
    return `${query.series} series, ${query.points} ${query.points === 1 ? "point" : "points"}`
  }
  return `${query.points} ${query.points === 1 ? "point" : "points"}`
}
