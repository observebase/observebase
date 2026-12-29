import type { components } from "@/api/schema.gen"
type AgentStep = components["schemas"]["AgentStep"]
type RunSummary = components["schemas"]["AnswerRunSummary"]

export function evidenceNumeral(label: string): string {
  return /^E([0-9]+)$/.exec(label)?.[1] ?? label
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
  return names.join(", ")
}
