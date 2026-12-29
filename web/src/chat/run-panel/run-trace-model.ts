import type { Answer } from "@/answers/queries"
import {
  datasourceNames,
  evidenceItems,
  type EvidenceItem,
} from "@/runs/claims-model"
import { queryResultText, windowText } from "@/runs/run-record"
import { sameWindow, type RerunWindow } from "@/runs/step-model"
import type { StatusTone } from "@/components/status-label"
import type { ExploreKind } from "@/datasources/sources"
import {
  runSummaryText,
  runToolsText,
} from "@/conversation/thread-answer-model"
import type { ObservebaseRequest } from "@/observebase/queries"
import type { Step } from "@/observebase/request-model"

import { isWorking } from "../chat-messages"
import { clockTime, durationText } from "../message-model"
import {
  requestKindWord,
  costText,
  modelLabel,
  runAuthorName,
} from "../thread/thread-model"

export const runTabs = ["trace", "hypotheses", "evidence"] as const

export type RunTab = (typeof runTabs)[number]

export function shownRunTabs(hypotheses: number): readonly RunTab[] {
  return runTabs.filter((tab) => tab !== "hypotheses" || hypotheses > 0)
}

export type RunStateWord = { word: string; tone: StatusTone }

export type EvidenceRow = {
  item: EvidenceItem
  stepIndex: number | null
  stepMessage: string | null
}

export function runStateWord(
  request: Pick<ObservebaseRequest, "state">
): RunStateWord {
  if (request.state === "input_required") {
    return { word: "Waiting for an answer", tone: "warning" }
  }
  if (isWorking(request.state)) return { word: "Working", tone: "running" }
  switch (request.state) {
    case "failed":
      return { word: "Failed", tone: "critical" }
    case "canceled":
      return { word: "Stopped", tone: "warning" }
    default:
      return { word: "Done", tone: "ok" }
  }
}

export function runSubline(request: ObservebaseRequest): string {
  const kind = requestKindWord(request) ?? "Run"
  const by = `${kind} by ${runAuthorName(request.assigned_to?.name, request.scope?.custom_agent?.name)}`
  if (request.started_at === null) return by
  const from = clockTime(request.started_at)
  if (request.finished_at === null) return `${by}, started ${from}`
  return `${by}, ${from} to ${clockTime(request.finished_at)}`
}

export function tokenText(
  usage: Pick<
    NonNullable<ObservebaseRequest["usage"]>,
    "input_tokens" | "output_tokens"
  > | null
): string | null {
  if (usage === null) return null
  const total = usage.input_tokens + usage.output_tokens
  if (total < 1000) return `${total} ${total === 1 ? "token" : "tokens"}`
  if (total < 999_950) return `${(total / 1000).toFixed(1)}k tokens`
  return `${(total / 1_000_000).toFixed(1)}M tokens`
}

function present(value: string | null | undefined): string | null {
  return value === undefined || value === null || value === "" ? null : value
}

type ModelNames = Parameters<typeof modelLabel>[1]

export function modelEffortText(
  request: ObservebaseRequest,
  models: ModelNames = []
): string | null {
  const model = present(request.model) ?? present(request.usage?.model)
  if (model === null) return null
  const name = modelLabel(model, models)
  const effort = present(request.effort) ?? present(request.usage?.effort)
  return effort === null
    ? name
    : `${name}, ${effort.charAt(0).toUpperCase()}${effort.slice(1)}`
}

export function runRange(request: ObservebaseRequest): {
  from: string | null
  to: string | null
} {
  if (request.from !== null && request.to !== null) {
    return { from: request.from, to: request.to }
  }
  const finding = request.finding ?? null
  return finding === null
    ? { from: null, to: null }
    : { from: finding.from, to: finding.to }
}

export function rerunWindow(request: ObservebaseRequest): RerunWindow | null {
  return sameWindow(request) ?? sameWindow(runRange(request))
}

export function runWindowText(request: ObservebaseRequest): string | null {
  const finding = request.finding ?? null
  const shown =
    windowText(request) ??
    (finding === null
      ? null
      : windowText({
          from: finding.from,
          to: finding.to,
          as_of: finding.as_of,
          scope: request.scope ?? null,
        }))
  return shown
}

function stepCountText(count: number): string {
  return `${count} ${count === 1 ? "step" : "steps"}`
}

const confidenceWords = { high: "High", medium: "Medium", low: "Low" } as const

type RunSummary = Parameters<typeof runSummaryText>[0] &
  Parameters<typeof runToolsText>[0]

export type RunFact = { label: string; value: string }

function joined(...parts: (string | null)[]): string | null {
  const shown = parts.filter((part) => part !== null)
  return shown.length === 0 ? null : shown.join(", ")
}

type MaybeFact = { label: string; value: string | null }

function known(facts: readonly MaybeFact[]): RunFact[] {
  return facts.flatMap(({ label, value }) =>
    value === null ? [] : [{ label, value }]
  )
}

function answerFacts(
  finding: Answer,
  datasources: ReadonlyMap<string, string>
): MaybeFact[] {
  const names = datasourceNames(finding, datasources)
  const { checked, not_checked: notChecked, confidence } = finding
  return [
    {
      label: "Confidence",
      value: confidence == null ? null : confidenceWords[confidence],
    },
    {
      label: "Checked",
      value: joined(...(checked ?? []).map((uid) => names.get(uid) ?? uid)),
    },
    {
      label: "Not checked",
      value: joined(
        ...(notChecked ?? []).map(({ datasource, name }) =>
          datasource === null ? name : (names.get(datasource) ?? name)
        )
      ),
    },
  ]
}

export function factsOfAnswer(
  finding: Answer,
  summary: RunSummary | null,
  datasources: ReadonlyMap<string, string>
): RunFact[] {
  return known([
    {
      label: "Work",
      value: summary === null ? null : runSummaryText(summary),
    },
    {
      label: "Read through MCP",
      value: summary === null ? null : runToolsText(summary),
    },
    {
      label: "Window",
      value: windowText({
        from: finding.from,
        to: finding.to,
        as_of: finding.as_of,
        scope: null,
      }),
    },
    ...answerFacts(finding, datasources),
  ])
}

export function runFacts(
  request: ObservebaseRequest,
  models: ModelNames = [],
  datasources: ReadonlyMap<string, string> = new Map()
): RunFact[] {
  const finding = request.finding ?? null
  const state = runStateWord(request)
  return known([
    { label: "State", value: state.tone === "ok" ? null : state.word },
    {
      label: "Time",
      value: joined(
        durationText(request.started_at, request.finished_at),
        stepCountText(request.steps.length)
      ),
    },
    {
      label: "Cost",
      value: joined(costText(request), tokenText(request.usage)),
    },
    { label: "Model", value: modelEffortText(request, models) },
    { label: "Window", value: runWindowText(request) },
    ...(finding === null ? [] : answerFacts(finding, datasources)),
  ])
}

const shortestShownStepMs = 50

export function stepDurationText(ms: number): string {
  if (ms < shortestShownStepMs) return ""
  if (ms < 10_000) return `${(Math.max(0, ms) / 1000).toFixed(1)} s`
  const seconds = Math.round(ms / 1000)
  if (seconds < 60) return `${seconds} s`
  const minutes = Math.floor(seconds / 60)
  const rest = seconds % 60
  return rest === 0 ? `${minutes} min` : `${minutes} min ${rest} s`
}

export function evidenceNumber(id: string): string {
  const match = /^evidence-([0-9]+)$/.exec(id)
  return match?.[1] ?? id
}

export function stepResultText(step: Step): string | null {
  return step.query === undefined ? null : queryResultText(step.query)
}

export function stepMetaText(step: Step): string {
  const evidenceId = step.query?.evidence_id
  return [
    step.source,
    stepResultText(step),
    evidenceId === undefined ? null : `evidence ${evidenceNumber(evidenceId)}`,
  ]
    .filter((part) => part !== undefined && part !== null && part !== "")
    .join(" · ")
}

export function evidenceStepIndex(
  steps: readonly Step[],
  evidenceId: string
): number | null {
  const index = steps.findLastIndex(
    (step) => step.status === "ok" && step.query?.evidence_id === evidenceId
  )
  return index < 0 ? null : index
}

export function evidenceRows(
  finding: Answer | null,
  steps: readonly Step[]
): EvidenceRow[] {
  if (finding === null) return []
  return evidenceItems(finding).map((item) => {
    const stepIndex = evidenceStepIndex(steps, item.id)
    return {
      item,
      stepIndex,
      stepMessage:
        stepIndex === null ? null : (steps[stepIndex]?.message ?? null),
    }
  })
}

export function stepElementId(requestId: string, index: number): string {
  return `run-panel-${requestId}-step-${index}`
}

export function evidenceElementId(requestId: string, id: string): string {
  return `run-panel-${requestId}-${id}`
}

function prettyJson(text: string): string {
  if (!/^\s*[[{]/.test(text)) return text
  let out = ""
  let depth = 0
  let inString = false
  let escaped = false
  const newline = () => "\n" + "  ".repeat(depth)
  for (let i = 0; i < text.length; i++) {
    const ch = text.charAt(i)
    if (inString) {
      out += ch
      if (escaped) escaped = false
      else if (ch === "\\") escaped = true
      else if (ch === '"') inString = false
      continue
    }
    switch (ch) {
      case '"':
        inString = true
        out += ch
        break
      case "{":
      case "[": {
        const next = text.charAt(i + 1)
        if (next === "}" || next === "]") {
          out += ch + next
          i++
          break
        }
        depth++
        out += ch + newline()
        break
      }
      case "}":
      case "]":
        depth = Math.max(0, depth - 1)
        out += newline() + ch
        break
      case ",":
        out += "," + newline()
        break
      case ":":
        out += ": "
        break
      default:
        if (!/\s/.test(ch)) out += ch
    }
  }
  return out
}

export const stepCallCutText = "Cut at 4 KB"

export type StepCallBlock = {
  label: "Input" | "Output"
  text: string
  cut: boolean
}

export function stepCallBlocks(step: Step): StepCallBlock[] {
  const blocks: StepCallBlock[] = []
  if (step.input !== undefined && step.input !== "") {
    blocks.push({
      label: "Input",
      text: prettyJson(step.input),
      cut: step.input_truncated === true,
    })
  }
  if (step.output !== undefined && step.output !== "") {
    blocks.push({
      label: "Output",
      text: step.output,
      cut: step.output_truncated === true,
    })
  }
  return blocks
}

type TraceStep = { step: Step; index: number }

export type CodeGroup = {
  kind: "code"
  key: string
  steps: TraceStep[]
  durationMs: number
  failed: boolean
}

export type TraceRow = ({ kind: "step" } & TraceStep) | CodeGroup

export const codeGroupLabel = "Ran code"

const runCodeTool = "run_code"

function spanMs(steps: readonly TraceStep[]): number {
  let start = Infinity
  let end = -Infinity
  for (const { step } of steps) {
    const at = Date.parse(step.at)
    start = Math.min(start, at)
    end = Math.max(end, at + step.duration_ms)
  }
  if (Number.isFinite(start) && Number.isFinite(end)) return end - start
  return steps.reduce((sum, { step }) => sum + step.duration_ms, 0)
}

function codeGroup(codeRun: string, steps: TraceStep[]): CodeGroup {
  return {
    kind: "code",
    key: `${codeRun}-${steps[0]?.index ?? 0}`,
    steps,
    durationMs: spanMs(steps),
    failed: steps.some(({ step }) => step.status === "error"),
  }
}

export function traceRows(steps: readonly Step[]): TraceRow[] {
  const rows: (
    | ({ kind: "step" } & TraceStep)
    | { kind: "code"; codeRun: string; steps: TraceStep[] }
  )[] = []
  steps.forEach((step, index) => {
    const codeRun = present(step.code_run)
    const last = rows.at(-1)
    if (codeRun === null) rows.push({ kind: "step", step, index })
    else if (last?.kind === "code" && last.codeRun === codeRun)
      last.steps.push({ step, index })
    else rows.push({ kind: "code", codeRun, steps: [{ step, index }] })
  })
  return rows.map((row) =>
    row.kind === "step" ? row : codeGroup(row.codeRun, row.steps)
  )
}

export function codeGroupMetaText(group: CodeGroup): string {
  const reads = group.steps.length
  const failed = group.steps.filter(({ step }) => step.status === "error")
  return [
    runCodeTool,
    `${reads} ${reads === 1 ? "read" : "reads"}`,
    failed.length === 0 ? null : `${failed.length} failed`,
  ]
    .filter((part) => part !== null)
    .join(" · ")
}

export type StepIconKind =
  "failed" | "reasoning" | "answer" | "metrics" | "logs" | "traces" | "read"

const traceTools = /trace|span|slow_path/

export function stepIconKind(
  step: Pick<Step, "status" | "phase" | "tool">,
  explore: ExploreKind | null
): StepIconKind {
  if (step.status === "error") return "failed"
  if (step.phase === "save" || step.tool.startsWith("save_")) return "answer"
  if (step.phase === "stage" || step.phase === "ledger") return "reasoning"
  if (explore !== null) return explore
  if (traceTools.test(step.tool)) return "traces"
  if (step.tool.includes("log")) return "logs"
  return "read"
}

export type StepBar = { left: number; width: number }

const minBarPercent = 2

export function stepBar(
  step: Pick<Step, "at" | "duration_ms">,
  run: Pick<ObservebaseRequest, "started_at" | "finished_at">,
  now: number
): StepBar | null {
  if (run.started_at === null) return null
  const start = Date.parse(run.started_at)
  const end = run.finished_at === null ? now : Date.parse(run.finished_at)
  const ended = Date.parse(step.at)
  const total = end - start
  if (!(total > 0) || Number.isNaN(ended)) return null
  const percent = (ms: number) => Math.min(100, Math.max(0, (ms / total) * 100))
  const width = Math.max(minBarPercent, percent(step.duration_ms))
  const left = Math.min(100 - width, percent(ended - step.duration_ms - start))
  return { left, width }
}
