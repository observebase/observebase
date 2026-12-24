import type { components } from "@/api/schema.gen"

import { datasourceNames } from "@/runs/claims-model"

type Finding = components["schemas"]["Finding"]
type AgentStep = components["schemas"]["AgentStep"]
type Claim = components["schemas"]["FindingClaim"]
type RunSummary = components["schemas"]["AnswerRunSummary"]

export function evidenceNumeral(label: string): string {
  return /^E([0-9]+)$/.exec(label)?.[1] ?? label
}

export function citesEvidence(claims: readonly Claim[]): boolean {
  return claims.some((claim) => !claim.inferred && claim.evidence.length > 0)
}

export function answerMetaText(steps: number, took: string | undefined) {
  return [`${steps} ${steps === 1 ? "step" : "steps"}`, took]
    .filter((part) => part !== undefined)
    .join(" · ")
}

export function coverageLineText(
  finding: Pick<Finding, "checked" | "checked_datasources" | "not_checked">,
  window: string | null
): string | null {
  const names = datasourceNames(finding)
  const checked = (finding.checked ?? []).map((uid) => names.get(uid) ?? uid)
  const notChecked = (finding.not_checked ?? []).map((item) =>
    item.datasource === null
      ? item.name
      : (names.get(item.datasource) ?? item.name)
  )
  const parts = [
    window === null ? null : `Window ${window}`,
    checked.length === 0 ? null : `Checked ${checked.join(", ")}`,
    notChecked.length === 0 ? null : `Not checked ${notChecked.join(", ")}`,
  ].filter((part) => part !== null)
  return parts.length === 0 ? null : parts.join(" · ")
}

export type StepMark = "ok" | "error" | "live"

const shownStepMarks = 24

export function stepMarks(
  steps: readonly Pick<AgentStep, "status">[],
  running: boolean
): StepMark[] {
  const marks: StepMark[] = steps.map((step) =>
    step.status === "error" ? "error" : "ok"
  )
  if (running) marks.push("live")
  return marks.slice(-shownStepMarks)
}

export function stepsLabel(steps: number, running: boolean): string {
  const count = `${steps} ${steps === 1 ? "step" : "steps"}`
  return running ? `${count}, working on the next` : count
}

const workedBy: Record<RunSummary["assigned_kind"], string> = {
  builtin: "Observer",
  mcp: "connected agent",
  service_account: "service account",
  a2a: "A2A agent",
}

export function runSummaryText(
  run: Pick<RunSummary, "calls" | "assigned_kind">
): string {
  const noun = run.assigned_kind === "builtin" ? "call" : "MCP call"
  const calls = `${run.calls} ${noun}${run.calls === 1 ? "" : "s"}`
  return `${calls} · ${workedBy[run.assigned_kind]}`
}

export function runToolsText(
  run: Pick<RunSummary, "tools" | "assigned_kind">
): string | null {
  const tools =
    run.assigned_kind === "builtin"
      ? run.tools.filter((tool) => tool.source !== null)
      : run.tools
  if (tools.length === 0) return null
  const names = tools.map((tool) =>
    tool.source === null ? tool.name : `${tool.name} (${tool.source})`
  )
  return `Read through MCP: ${names.join(", ")}`
}

export function answerKind(
  finding: Pick<Finding, "root_cause" | "causes" | "hypotheses">
): "Investigate" | "Ask" {
  return finding.root_cause != null ||
    (finding.causes?.length ?? 0) > 0 ||
    (finding.hypotheses?.length ?? 0) > 0
    ? "Investigate"
    : "Ask"
}
