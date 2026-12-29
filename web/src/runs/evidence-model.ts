import { sidebarCollapsedWidth } from "@/shell/sidebar-width"
import { isDataPanel, isPanelQuery, type DataPanel, type Panel } from "@/spec"

export function shownSidebarWidth(sidebar: {
  width: number
  collapsed: boolean
  folded: boolean
}): number {
  return sidebar.collapsed || sidebar.folded
    ? sidebarCollapsedWidth
    : sidebar.width
}

export function firstQueryText(panel: Panel): string | null {
  if (!isDataPanel(panel)) return null
  const query = panel.queries.find(
    (entry) => isPanelQuery(entry) && entry.hide !== true
  )
  if (query === undefined || !isPanelQuery(query)) return null
  return query.query.trim() === "" ? null : query.query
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
