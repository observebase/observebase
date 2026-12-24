import { sentence } from "@/api/errors"
import type { components } from "@/api/schema.gen"
import type { StatusTone } from "@/components/status-label"

export type HealthKind = components["schemas"]["HealthProblemKind"]
export type HealthProblem = components["schemas"]["HealthProblem"]
export type HealthItem = components["schemas"]["HealthItem"]
export type HealthJob = components["schemas"]["HealthJob"]
export type HealthSummary = components["schemas"]["HealthSummary"]
type RepairsQueued = components["schemas"]["RepairsQueued"]

export const healthKinds: readonly HealthKind[] = [
  "query_failed",
  "variable_failed",
  "no_data",
  "duplicate_title",
  "unopened",
]

export const kindLabels: Record<HealthKind, string> = {
  query_failed: "Query fails",
  variable_failed: "Variable resolves to nothing",
  no_data: "No data",
  duplicate_title: "Duplicate title",
  unopened: "Not opened in 90 days",
}

export const kindTones: Record<HealthKind, StatusTone> = {
  query_failed: "critical",
  variable_failed: "critical",
  no_data: "warning",
  duplicate_title: "none",
  unopened: "none",
}

const repairableKinds: ReadonlySet<HealthKind> = new Set([
  "query_failed",
  "variable_failed",
  "no_data",
])

const runStartWaitMs = 60_000

export const importedFilter = "imported"

const importedLabel = "Imported, not verified"

export type ProblemFilter = "any" | HealthKind | typeof importedFilter

export function isProblemFilter(value: unknown): value is ProblemFilter {
  return (
    value === "any" ||
    value === importedFilter ||
    healthKinds.some((kind) => kind === value)
  )
}

export const problemFilterLabels: Record<ProblemFilter, string> = {
  any: "Any problem",
  ...kindLabels,
  [importedFilter]: importedLabel,
}

export function sortProblems(problems: readonly HealthProblem[]) {
  return problems.toSorted(
    (a, b) =>
      healthKinds.indexOf(a.kind) - healthKinds.indexOf(b.kind) ||
      problemSubject(a).localeCompare(problemSubject(b))
  )
}

export function problemSubject(problem: HealthProblem): string {
  if (problem.variable !== null) return `Variable ${problem.variable}`
  if (problem.panel_title !== null) return problem.panel_title
  if (problem.panel_id !== null) return `Panel ${problem.panel_id}`
  return ""
}

const checkedKinds: ReadonlySet<HealthKind> = new Set([
  "query_failed",
  "variable_failed",
  "no_data",
])

export const recheckPendingLabel = "Recheck pending"

export const recheckPendingText =
  "This dashboard changed since the last check and is waiting for a recheck."

export function awaitsRecheck(item: HealthItem): boolean {
  return item.state === "outdated"
}

export function currentProblems(item: HealthItem): HealthProblem[] {
  if (item.state !== "outdated") return item.problems
  return item.problems.filter((p) => !checkedKinds.has(p.kind))
}

export function dashboardProblems(item: HealthItem): HealthProblem[] {
  return currentProblems(item).filter((p) => p.kind !== "unopened")
}

const failingKinds: ReadonlySet<HealthKind> = new Set([
  "query_failed",
  "variable_failed",
])

export function failingQueryCount(item: HealthItem): number {
  return dashboardProblems(item).filter((p) => failingKinds.has(p.kind)).length
}

export function panelProblems(
  item: HealthItem,
  drawnVersion: number
): ReadonlyMap<string, readonly HealthProblem[]> {
  const byPanel = new Map<string, HealthProblem[]>()
  if (item.checked_version !== drawnVersion) return byPanel
  for (const problem of item.problems) {
    if (problem.panel_id === null) continue
    const list = byPanel.get(problem.panel_id) ?? []
    list.push(problem)
    byPanel.set(problem.panel_id, list)
  }
  return byPanel
}

function counted(count: number, singular: string, plural: string): string {
  return `${count} ${count === 1 ? singular : plural}`
}

function problemWord(count: number): string {
  return count === 1 ? "problem" : "problems"
}

export function problemCountText(count: number): string {
  return `${count} ${problemWord(count)}`
}

function dashboardCountText(count: number): string {
  return counted(count, "dashboard", "dashboards")
}

export function moreProblemsText(count: number): string {
  return counted(count, "more problem", "more problems")
}

export function worstTone(problems: readonly HealthProblem[]): StatusTone {
  const [worst] = sortProblems(problems)
  return worst === undefined ? "none" : kindTones[worst.kind]
}

export function canRepair(item: HealthItem): boolean {
  return (
    item.can_edit &&
    currentProblems(item).some((p) => repairableKinds.has(p.kind))
  )
}

export function repairLabel(problems: readonly HealthProblem[]): string {
  return problems.filter((p) => repairableKinds.has(p.kind)).length > 1
    ? "Repair all"
    : "Repair"
}

export type ProblemGroup = {
  kind: HealthKind
  message: string | null
  subjects: string[]
}

export function groupProblems(
  problems: readonly HealthProblem[]
): ProblemGroup[] {
  const groups = new Map<string, ProblemGroup>()
  for (const problem of sortProblems(problems)) {
    const key = JSON.stringify([problem.kind, problem.message])
    const group = groups.get(key) ?? {
      kind: problem.kind,
      message: problem.message,
      subjects: [],
    }
    groups.set(key, group)
    const subject = problemSubject(problem)
    if (subject !== "") group.subjects.push(subject)
  }
  return [...groups.values()]
}

export function healthCellText(
  item: HealthItem
): { group: ProblemGroup; more: number } | null {
  const [group] = groupProblems(currentProblems(item))
  if (group === undefined) return null
  const more = dashboardProblems(item).filter(
    (p) => p.kind !== group.kind || p.message !== group.message
  ).length
  return { group, more }
}

export const healthyLabel = "Queries OK"

export function isHealthy(item: HealthItem): boolean {
  return (
    item.checked_at !== null &&
    item.skipped === null &&
    !awaitsRecheck(item) &&
    dashboardProblems(item).length === 0 &&
    !repairActive(item)
  )
}

export function subjectNoun(group: ProblemGroup): string {
  return group.kind === "variable_failed" ? "variables" : "panels"
}

export function subjectSummary(group: ProblemGroup): string | null {
  const [only, ...rest] = group.subjects
  if (only === undefined) return null
  if (rest.length === 0) return only
  return `${group.subjects.length} ${subjectNoun(group)}`
}

export function problemText(
  problem: Pick<HealthProblem, "kind" | "message">
): string | null {
  if (problem.kind === "no_data") return "No data in the last 7 days."
  return problem.message === null ? null : sentence(problem.message)
}

const noAgentReason = "No agent is configured"

export type RepairAction =
  | { kind: "queued" }
  | { kind: "running" }
  | { kind: "repaired"; version: number }
  | { kind: "proposed" }
  | {
      kind: "failed"
      error: string | null
      canRetry: boolean
      disabledReason: string | null
    }
  | { kind: "repair"; disabledReason: string | null }
  | { kind: "open" }

export function repairAction(
  item: HealthItem,
  agentAvailable: boolean
): RepairAction {
  const disabledReason = agentAvailable ? null : noAgentReason
  const repair = item.repair
  switch (repair?.outcome) {
    case "queued":
      return { kind: "queued" }
    case "running":
      return { kind: "running" }
    case "proposed":
      return { kind: "proposed" }
    case "failed":
      return {
        kind: "failed",
        error: repair.error === null ? null : sentence(repair.error),
        canRetry: canRepair(item),
        disabledReason,
      }
    case "repaired":
      if (repair.version !== null) {
        return { kind: "repaired", version: repair.version }
      }
  }
  return canRepair(item) ? { kind: "repair", disabledReason } : { kind: "open" }
}

export function repairStatus(action: RepairAction): SummaryLabel | null {
  switch (action.kind) {
    case "queued":
      return { tone: "running", label: "Repair queued" }
    case "running":
      return { tone: "running", label: "Repairing" }
    case "repaired":
      return { tone: "ok", label: "Repaired" }
    case "proposed":
      return { tone: "none", label: "Repair proposed" }
    case "failed":
      return { tone: "critical", label: "Repair failed" }
    default:
      return null
  }
}

function repairActive(item: HealthItem): boolean {
  return item.repair?.outcome === "queued" || item.repair?.outcome === "running"
}

export type SummaryLabel = { tone: StatusTone; label: string }

export function summaryLabels(summary: HealthSummary): SummaryLabel[] {
  const labels: [number, StatusTone, string][] = [
    [summary.failing, "critical", "failing"],
    [summary.no_data, "warning", "without data"],
    [summary.unopened, "none", "not opened in 90 days"],
    [summary.duplicate_titles, "none", "with a duplicate title"],
  ]
  return labels
    .filter(([count]) => count > 0)
    .map(([count, tone, state]) => ({
      tone,
      label: `${dashboardCountText(count)} ${state}`,
    }))
}

const skipTexts: Record<RepairsQueued["skipped"][number]["reason"], string> = {
  active: "A revision is already queued or running on this dashboard.",
  nothing_to_repair: "The last check found nothing to repair.",
  not_found: "The dashboard no longer exists.",
  forbidden_role: "You cannot edit this dashboard.",
  provisioned:
    "This is a starter dashboard that releases keep current. Duplicate it to repair a copy.",
}

export function repairOutcomeText(outcome: RepairsQueued): string {
  if (outcome.queued.length > 0) {
    return "Repair queued. It arrives as a proposal to review on the dashboard."
  }
  const skipped = outcome.skipped[0]
  return skipped === undefined
    ? "No repair queued."
    : `No repair queued. ${skipTexts[skipped.reason]}`
}

export function lastRunProblem(job: HealthJob): SummaryLabel | null {
  if (job.running) return null
  switch (job.last_outcome) {
    case "failed":
      return { tone: "critical", label: "Last run failed" }
    case "interrupted":
      return { tone: "warning", label: "Last run was interrupted" }
    default:
      return null
  }
}

export type RunRequest = { previousStart: string | null; at: number }

export function pollHealth(
  job: HealthJob | undefined,
  items: readonly HealthItem[],
  run: RunRequest | null,
  now: number
): boolean {
  if (items.some(repairActive)) return true
  if (job === undefined) return false
  if (job.running) return true
  if (run === null || job.last_started_at !== run.previousStart) return false
  return now - run.at < runStartWaitMs
}
