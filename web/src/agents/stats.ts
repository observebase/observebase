import type { components } from "@/api/schema.gen"
import { formatShortRelative } from "@/lib/time"

export type Stats = components["schemas"]["AgentRunStats"]
type ServiceAccountPresence =
  components["schemas"]["AgentServiceAccountList"]["service_accounts"][number]["presence"]
export type Scope = NonNullable<
  components["schemas"]["AgentsOverview"]["observebase_agent"]
>["scope"]

const usd = new Intl.NumberFormat("en-US", {
  style: "currency",
  currency: "USD",
})

export function costText(cost: number | null): string {
  if (cost === null) return "Not priced"
  if (cost > 0 && cost < 0.01) return "<$0.01"
  return usd.format(cost)
}

function waitText(seconds: number | null): string {
  if (seconds === null) return "No runs"
  const whole = Math.round(seconds)
  if (whole < 60) return `${whole} s`
  const minutes = Math.round(whole / 60)
  if (minutes < 60) return `${minutes} min`
  return `${Math.round(minutes / 60)} h`
}

function costValue(stats: Stats): string {
  const text = costText(stats.cost_usd)
  if (stats.cost_usd === null || stats.unpriced_runs === 0) return text
  return `at least ${text}`
}

function unpricedNote(runs: number): string | undefined {
  if (runs === 0) return undefined
  return `${runs} ${runs === 1 ? "run" : "runs"} without usage`
}

export type StatCell = {
  label: string
  value: string
  note?: string | undefined
}

export function statCells(stats: Stats | null): StatCell[] {
  if (stats === null) return []
  return [
    { label: "Runs", value: String(stats.runs) },
    { label: "Failed", value: String(stats.failed) },
    {
      label: "Cost",
      value: costValue(stats),
      note: unpricedNote(stats.unpriced_runs),
    },
    { label: "Median wait", value: waitText(stats.median_queue_wait_seconds) },
  ]
}

export function scopeLine(scope: Scope): string {
  return scope === "workspace" ? "Last 7 days, everyone" : "Last 7 days, yours"
}

export type Presence = ServiceAccountPresence

export function presenceLabel(
  presence: Presence,
  lastSeenAt: string | null,
  now = Date.now()
): string {
  if (presence === "working") return "Working"
  if (presence === "listening") return "Listening"
  if (lastSeenAt === null) return "Never seen"
  return `Offline, last seen ${formatShortRelative(lastSeenAt, now).toLowerCase()}`
}
