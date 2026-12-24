import { railPanelWidth } from "@/components/dock/panel-width"
import { sidebarCollapsedWidth } from "@/shell/sidebar-width"
import { isDataPanel, isPanelQuery, type DataPanel, type Panel } from "@/spec"

import type { EvidenceItem } from "./claims-model"

import { durationText, evidenceElementId, queryResultText } from "./run-record"

const chatColumnWidth = 760
const pageGutters = 48

const railContentWidth = chatColumnWidth + pageGutters + railPanelWidth

export function shownSidebarWidth(sidebar: {
  width: number
  collapsed: boolean
  folded: boolean
}): number {
  return sidebar.collapsed || sidebar.folded
    ? sidebarCollapsedWidth
    : sidebar.width
}

export function railDocks(viewport: number, sidebar: number): boolean {
  return viewport - sidebar >= railContentWidth
}

export type RailRun = { id: string; evidence: number }

export function railRun<T extends RailRun>(
  runs: readonly T[],
  picked: string | null
): T | null {
  const withEvidence = runs.filter((run) => run.evidence > 0)
  return (
    withEvidence.find((run) => run.id === picked) ?? withEvidence.at(-1) ?? null
  )
}

export function railDiff<T extends { requestId: string }>(
  diffs: readonly T[],
  pickedRun: string | null,
  shownRun: string | null
): T | null {
  return (
    diffs.find((diff) => diff.requestId === pickedRun) ??
    diffs.find((diff) => diff.requestId === shownRun) ??
    diffs.at(-1) ??
    null
  )
}

export function pickedFirst<T extends { id: string }>(
  items: readonly T[],
  picked: string | null
): readonly T[] {
  const first = items.find((item) => item.id === picked)
  return first === undefined
    ? items
    : [first, ...items.filter((item) => item !== first)]
}

export function railFigureId(requestId: string, evidenceId: string): string {
  return `rail-${evidenceElementId(requestId, evidenceId)}`
}

export function firstQueryText(panel: Panel): string | null {
  if (!isDataPanel(panel)) return null
  const query = panel.queries.find(
    (entry) => isPanelQuery(entry) && entry.hide !== true
  )
  if (query === undefined || !isPanelQuery(query)) return null
  return query.query.trim() === "" ? null : query.query
}

const askedQueryLength = 1000

export const askQuestionLength = 2000

export function askAboutEvidence(
  item: Pick<EvidenceItem, "label" | "title" | "from" | "to">,
  query: string | null,
  question: string
): string {
  const chars = Array.from(query?.trim() ?? "")
  const shown =
    chars.length > askedQueryLength
      ? `${chars.slice(0, askedQueryLength - 1).join("")}…`
      : chars.join("")
  const about = [
    `${item.from} to ${item.to}`,
    ...(shown === "" ? [] : [`query: ${shown}`]),
  ].join(", ")
  return `About evidence ${item.label} "${item.title}" of your answer above (${about}):\n${question.trim()}`
}

export function evidenceDataPanel(
  panels: readonly Panel[],
  evidenceId: string
): DataPanel | null {
  const panel = panels.find((entry) => entry.id === evidenceId)
  return panel !== undefined && isDataPanel(panel) ? panel : null
}

export function slotPanel(
  panel: DataPanel,
  slot: { id: string; y: number; title: string }
): DataPanel {
  return {
    ...panel,
    id: slot.id,
    title: slot.title,
    gridPos: { x: 0, y: slot.y, w: 24, h: panel.gridPos.h },
  }
}

type StepRead = {
  status: "ok" | "error"
  duration_ms: number
  query?:
    | {
        rows: number
        series: number
        points: number
        empty: boolean
        evidence_id?: string | undefined
      }
    | undefined
}

export function evidenceRead<T extends StepRead>(
  steps: readonly T[],
  evidenceId: string
): T | null {
  return (
    steps.findLast(
      (step) => step.status === "ok" && step.query?.evidence_id === evidenceId
    ) ?? null
  )
}

export function readCount(steps: readonly StepRead[]): number {
  return steps.filter((step) => step.query !== undefined).length
}

const railTableRows = 5

const railTableMaxRows = 25

export function readMeta(
  step: StepRead,
  table: boolean,
  showAll: boolean
): { text: string; hiddenRows: number | null } {
  const query = step.query
  const took = durationText(step.duration_ms)
  if (query === undefined) return { text: took, hiddenRows: null }
  if (table && !showAll && query.rows > railTableRows) {
    return {
      text: `${railTableRows} of ${query.rows} rows · ${took}`,
      hiddenRows: query.rows,
    }
  }
  return { text: `${queryResultText(query)} · ${took}`, hiddenRows: null }
}

export function railTableHeight(
  rows: number,
  showAll: boolean,
  sizes: { chrome: number; header: number; row: number }
): number {
  const shown = showAll
    ? Math.min(Math.max(rows, 1), railTableMaxRows)
    : Math.min(Math.max(rows, 1), railTableRows)
  return sizes.chrome + sizes.header + shown * sizes.row
}

export function sparklineSeries(
  frames: readonly {
    fields: readonly {
      type: "time" | "number" | "string" | "bool" | "other"
      values: readonly unknown[]
    }[]
  }[]
): [number, number][] {
  for (const frame of frames) {
    const time = frame.fields.find((field) => field.type === "time")
    const value = frame.fields.find((field) => field.type === "number")
    if (time === undefined || value === undefined) continue
    const points: [number, number][] = []
    time.values.forEach((at, index) => {
      const number = value.values[index]
      if (typeof at === "number" && typeof number === "number") {
        points.push([at, number])
      }
    })
    if (points.length > 1) return points
  }
  return []
}

type LiveHypothesis = {
  id: string
  text: string
  status: "open" | "supported" | "ruled_out"
  evidence?: string[] | undefined
  next?: string | undefined
}

type SavedHypothesis = {
  text: string
  status: "confirmed" | "ruled_out"
  evidence: string[]
  detail: string | null
}

export type LedgerRow = {
  key: string
  label: string
  word: "Testing" | "Open" | "Supported" | "Confirmed" | "Ruled out"
  struck: boolean
  text: string
  lines: string[]
  next: string | null
  evidence: string[]
}

function sameText(a: string, b: string): boolean {
  return a.trim().toLowerCase() === b.trim().toLowerCase()
}

function liveWord(
  hypothesis: LiveHypothesis,
  focus: string | undefined,
  finished: boolean
): LedgerRow["word"] {
  switch (hypothesis.status) {
    case "open":
      return hypothesis.id === focus ? "Testing" : "Open"
    case "supported":
      return finished ? "Confirmed" : "Supported"
    case "ruled_out":
      return "Ruled out"
  }
}

export function ledgerRows(
  live: {
    hypotheses?: LiveHypothesis[] | undefined
    focus?: string | undefined
  } | null,
  saved: readonly SavedHypothesis[],
  finished: boolean
): LedgerRow[] {
  const hypotheses = live?.hypotheses ?? []
  if (hypotheses.length > 0) {
    return hypotheses.map((hypothesis, index) => ({
      key: hypothesis.id,
      label: `H${index + 1}`,
      word: liveWord(hypothesis, live?.focus, finished),
      struck: hypothesis.status === "ruled_out",
      text: hypothesis.text,
      lines: hypothesis.evidence ?? [],
      next: hypothesis.status === "open" ? (hypothesis.next ?? null) : null,
      evidence:
        saved.find((entry) => sameText(entry.text, hypothesis.text))
          ?.evidence ?? [],
    }))
  }
  return saved.map((hypothesis, index) => ({
    key: `saved-${index}`,
    label: `H${index + 1}`,
    word: hypothesis.status === "confirmed" ? "Confirmed" : "Ruled out",
    struck: hypothesis.status === "ruled_out",
    text: hypothesis.text,
    lines: hypothesis.detail === null ? [] : [hypothesis.detail],
    next: null,
    evidence: hypothesis.evidence,
  }))
}

export function liveRunId(
  turns: readonly {
    id: string
    summary: {
      status: "queued" | "running" | "succeeded" | "failed"
      kind?: "build" | "investigate" | undefined
      intent?: "ask" | "apply" | undefined
      redacted: boolean
    }
  }[]
): string | null {
  const last = turns.at(-1)
  if (last === undefined) return null
  const { status, kind, intent, redacted } = last.summary
  return (status === "queued" || status === "running") &&
    (kind === "investigate" || intent === "ask") &&
    !redacted
    ? last.id
    : null
}
