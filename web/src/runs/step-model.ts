import type { components } from "@/api/schema.gen"
import { stepRefusalText } from "@/chat/failure-text"

type AgentStep = components["schemas"]["AgentStep"]
type NotChecked = components["schemas"]["FindingNotChecked"]
type Scope = components["schemas"]["Scope"]

const typeNames: Record<string, string> = {
  prometheus: "Prometheus",
  clickhouse: "ClickHouse",
  loki: "Loki",
  tempo: "Tempo",
  jaeger: "Jaeger",
  elasticsearch: "Elasticsearch",
  opensearch: "OpenSearch",
}

const searchedTypes = ["loki", "tempo", "jaeger", "elasticsearch", "opensearch"]

const queryTools: Record<string, string> = {
  query_range: "query",
  query_instant: "query",
  measure_window: "measure",
  measure_aggregate: "aggregate",
}

const labelledPhases: readonly AgentStep["phase"][] = ["ledger", "stage"]

export type StepTitle = { action: string; label: string | null }

export function stepTitle(
  step: Pick<AgentStep, "tool" | "phase" | "message" | "query">,
  type: string | undefined,
  evidenceTitle: string | null
): StepTitle {
  const label = labelledPhases.includes(step.phase)
    ? step.message.trim() || null
    : evidenceTitle
  const tool = Object.hasOwn(queryTools, step.tool)
    ? queryTools[step.tool]
    : undefined
  if (step.query === undefined || tool === undefined) {
    return { action: tool ?? step.tool.replaceAll("_", " "), label }
  }
  const name =
    type !== undefined && Object.hasOwn(typeNames, type)
      ? typeNames[type]
      : undefined
  if (name === undefined || tool !== "query") return { action: tool, label }
  const verb =
    type !== undefined && searchedTypes.includes(type) ? "search" : "query"
  return { action: `${verb} ${name}`, label }
}

export type StepAction =
  { kind: "retry"; label: string } | { kind: "narrow" } | { kind: "widen" }

export type StepProblem = {
  tone: "unreachable" | "timeout" | "no-access" | "empty" | "failed"
  text: string
  action: StepAction | null
}

function soleName(
  notChecked: readonly NotChecked[],
  reason: NotChecked["reason"]
): string | null {
  const matching = notChecked.filter((item) => item.reason === reason)
  if (matching.length !== 1) return null
  const [only] = matching
  return only?.datasource_name ?? only?.name ?? null
}

function noAccess(name: string): StepProblem {
  return {
    tone: "no-access",
    text: `You cannot read ${name} (Admins only). Answered without it.`,
    action: null,
  }
}

export function stepProblem(
  step: Pick<
    AgentStep,
    "status" | "code" | "message" | "duration_ms" | "query"
  >,
  notChecked: readonly NotChecked[]
): StepProblem | null {
  if (step.status === "ok") {
    if (step.query?.empty !== true) return null
    return {
      tone: "empty",
      text: "Nothing matched in this window. That is a result, not an error.",
      action: { kind: "widen" },
    }
  }
  switch (step.code) {
    case "datasource_unavailable": {
      const name = soleName(notChecked, "unreachable")
      return {
        tone: "unreachable",
        text:
          name === null
            ? "The datasource is unreachable, so this answer leaves it out."
            : `${name} is unreachable, so this answer leaves it out.`,
        action: {
          kind: "retry",
          label: name === null ? "Try again" : `Retry with ${name}`,
        },
      }
    }
    case "query_timeout":
      return {
        tone: "timeout",
        text: `Timed out after ${Math.max(1, Math.round(step.duration_ms / 1000))} s.`,
        action: { kind: "narrow" },
      }
    case "admins_only_datasource": {
      const name = soleName(notChecked, "no_access")
      return noAccess(name ?? "this datasource")
    }
    case "unknown_datasource": {
      const name = soleName(notChecked, "no_access")
      if (name !== null) return noAccess(name)
    }
  }
  const refusal = stepRefusalText(step)
  const text = refusal ?? step.message.trim()
  return {
    tone: "failed",
    text: text === "" ? "This step failed." : text,
    action: null,
  }
}

const presets: readonly { label: string; ms: number; relative: string }[] = [
  { label: "15m", ms: 15 * 60_000, relative: "now-15m" },
  { label: "1h", ms: 3_600_000, relative: "now-1h" },
  { label: "6h", ms: 6 * 3_600_000, relative: "now-6h" },
  { label: "24h", ms: 24 * 3_600_000, relative: "now-24h" },
  { label: "7d", ms: 7 * 24 * 3_600_000, relative: "now-7d" },
]

export type RerunWindow = { label: string; from: string; to: string }

type WindowedRun = {
  from: string | null
  to: string | null
  scope?: Pick<Scope, "from" | "to"> | null | undefined
}

function windowMs(run: WindowedRun): { start: number; end: number } | null {
  if (run.from === null || run.to === null) return null
  const start = Date.parse(run.from)
  const end = Date.parse(run.to)
  if (Number.isNaN(start) || Number.isNaN(end) || end <= start) return null
  return { start, end }
}

function endsNow(run: WindowedRun): boolean {
  return run.scope?.to === "now"
}

function presetWindow(
  run: WindowedRun,
  end: number,
  preset: (typeof presets)[number]
): RerunWindow {
  return endsNow(run)
    ? { label: preset.label, from: preset.relative, to: "now" }
    : {
        label: preset.label,
        from: String(end - preset.ms),
        to: String(end),
      }
}

export function sameWindow(run: WindowedRun): RerunWindow | null {
  const from = run.scope?.from ?? null
  const to = run.scope?.to ?? null
  if (from !== null && from !== "" && to !== null && to !== "") {
    return { label: "", from, to }
  }
  const window = windowMs(run)
  if (window === null) return null
  return { label: "", from: String(window.start), to: String(window.end) }
}

export function narrowerWindow(run: WindowedRun): RerunWindow | null {
  const window = windowMs(run)
  if (window === null) return null
  const length = window.end - window.start
  const preset = presets.findLast((item) => item.ms < length * 0.99)
  return preset === undefined ? null : presetWindow(run, window.end, preset)
}

export function widerWindow(run: WindowedRun): RerunWindow | null {
  const window = windowMs(run)
  if (window === null) return null
  const length = window.end - window.start
  const preset = presets.find((item) => item.ms > length * 1.01)
  return preset === undefined ? null : presetWindow(run, window.end, preset)
}
