import type { components } from "@/api/schema.gen"

export type TimelineEntry = components["schemas"]["ObservationTimelineEntry"]

export type CatchUp = {
  firing: TimelineEntry[]
  resolved: number
  lastResolved: TimelineEntry | null
  verdict: TimelineEntry | null
  recovery: TimelineEntry | null
  finding: TimelineEntry | null
  deploy: TimelineEntry | null
}

export function catchUp(latestFirst: readonly TimelineEntry[]): CatchUp | null {
  const latest = new Map<string, TimelineEntry>()
  let firstAlert: TimelineEntry | null = null
  for (const entry of latestFirst) {
    if (entry.kind !== "alert_opened" && entry.kind !== "alert_resolved") {
      continue
    }
    if (entry.kind === "alert_opened") firstAlert = entry
    if (entry.alert_id !== null && !latest.has(entry.alert_id)) {
      latest.set(entry.alert_id, entry)
    }
  }
  if (firstAlert === null) return null
  const started = Date.parse(firstAlert.at)
  const states = [...latest.values()]
  const ended = states.filter((entry) => entry.kind === "alert_resolved")
  const last = (kind: TimelineEntry["kind"]) =>
    latestFirst.find((entry) => entry.kind === kind) ?? null
  const recovery = latestFirst.find(
    (entry) => entry.kind === "recovery" || entry.kind === "alert_opened"
  )
  return {
    firing: states.filter((entry) => entry.kind === "alert_opened"),
    resolved: ended.length,
    lastResolved: ended[0] ?? null,
    verdict: last("verdict"),
    recovery: recovery?.kind === "recovery" ? recovery : null,
    finding: last("finding"),
    deploy:
      latestFirst.find(
        (entry) => entry.kind === "deploy" && Date.parse(entry.at) <= started
      ) ?? null,
  }
}

const outcomes: Record<NonNullable<TimelineEntry["outcome"]>, string> = {
  act_now: "Act now",
  act_later: "Act later",
  fix_alert: "Fix the alert",
  recovered: "Recovered",
  not_recovered: "Not recovered",
  unknown: "Unknown",
}

export function outcomeText(entry: TimelineEntry): string {
  return entry.outcome === null ? "" : outcomes[entry.outcome]
}

const kinds: Record<TimelineEntry["kind"], string> = {
  alert_opened: "Alert fired",
  alert_resolved: "Alert resolved",
  verdict: "Verdict",
  recovery: "Recovery check",
  resolved: "Observation resolved",
  reopened: "Observation reopened",
  finding: "Finding",
  message: "Message",
  deploy: "Deploy",
}

export function kindText(entry: TimelineEntry): string {
  const outcome = outcomeText(entry)
  return outcome === "" ? kinds[entry.kind] : `${kinds[entry.kind]}: ${outcome}`
}
