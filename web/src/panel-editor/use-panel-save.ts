import { useState, type Dispatch } from "react"
import { useQueryClient } from "@tanstack/react-query"

import { ApiError } from "@/api/errors"
import { asDashboardSpec, latestDashboardQuery } from "@/dashboards/queries"
import { couldNotLoad } from "@/lib/copy"
import { useSpecValidator } from "@/lib/use-spec-validator"
import { findPanel, isDataPanel, type Dashboard, type Panel } from "@/spec"

import {
  defaultSaveSummary,
  normalisePanel,
  panelChanges,
  rebasePanel,
} from "./changes"
import {
  isEditablePanel,
  type EditablePanel,
  type EditorDraft,
  type DraftAction,
} from "./draft"
import { withNewPanel } from "./new-panel"
import { parsePanelJson } from "./panel-json"
import type { ResolveDatasource } from "./query-row"
import { onlyGridOverlap, withoutQuery, type Problem } from "./save-problem"

import type { EditorTarget } from "./editor-target"
import { isComplete } from "./save-blocked"
import { saveFailure } from "./save-failure"

const blockIssuePointer = "/panel"

function isGridOverlap(error: unknown): boolean {
  return (
    error instanceof ApiError &&
    error.status === 422 &&
    onlyGridOverlap(error.issues)
  )
}

export function usePanelSave({
  target,
  spec,
  version,
  panel,
  draft,
  dispatch,
  note,
  resolveDatasource,
  onSaved,
}: {
  target: EditorTarget
  spec: Dashboard
  version: number
  panel: EditablePanel
  draft: EditorDraft
  dispatch: Dispatch<DraftAction>
  note: string
  resolveDatasource: ResolveDatasource
  onSaved: () => void
}) {
  const queryClient = useQueryClient()
  const validate = useSpecValidator()
  const dashboard = target.kind === "dashboard" ? target : null
  const adding = dashboard?.adding ?? false
  const [saveState, setSaveState] = useState<"idle" | "pending" | "saved">(
    "idle"
  )
  const [problem, setProblem] = useState<Problem | null>(null)
  const [applying, setApplying] = useState(false)

  function summaryFor(saved: Panel, title: string): string {
    const written = note.trim()
    if (written !== "") return written
    if (adding) return `Add "${title}"`
    return defaultSaveSummary(
      panelChanges(draft.base, draft.panel),
      saved.title || saved.id
    )
  }

  function submit(
    source: Dashboard,
    parent: number,
    panelToSave: EditablePanel,
    acceptEmpty = false,
    replaced = false
  ) {
    if (!validate) return
    const entry = findPanel(source, panelToSave.id)
    if (!entry) {
      setProblem({ kind: "gone" })
      return
    }
    const normalised = normalisePanel(panelToSave)
    const parsed = parsePanelJson(
      JSON.stringify(normalised),
      source,
      normalised.id,
      validate
    )
    if (!parsed.ok) {
      setProblem(
        parent === draft.baseVersion
          ? { kind: "invalid", issues: parsed.issues }
          : { kind: "clash", version: parent, issues: parsed.issues }
      )
      return
    }
    setProblem(null)
    setSaveState("pending")
    const title = normalised.title || normalised.id
    const saved =
      target.kind === "block"
        ? target.save(parsed.panel)
        : target.save({
            patch: { upsert: [{ ...parsed.panel }] },
            summary: summaryFor(entry.panel, title),
            parent_version: parent,
            propose: target.propose,
            acceptEmpty,
          })
    saved.then(
      () => {
        setSaveState("saved")
        onSaved()
      },
      (error: unknown) => {
        setSaveState("idle")
        if (adding && !replaced && isGridOverlap(error)) {
          void applyToLatest(acceptEmpty, true)
          return
        }
        setProblem(
          saveFailure(error, {
            onDashboard: dashboard !== null,
            pointer: dashboard === null ? blockIssuePointer : entry.pointer,
            panel: normalised,
            resolve: (ref) => resolveDatasource(ref).uid,
          })
        )
      }
    )
  }

  async function withLatestPanel(
    onLatest: (latest: {
      spec: Dashboard
      version: number
      panel: EditablePanel
    }) => void
  ) {
    if (dashboard === null) {
      setProblem(null)
      onLatest({ spec, version, panel })
      return
    }
    setApplying(true)
    setProblem(null)
    try {
      const latest = await queryClient.query({
        ...latestDashboardQuery(queryClient, dashboard.dashboardId),
        staleTime: 0,
      })
      const savedSpec = asDashboardSpec(latest.version.spec)
      const latestSpec =
        adding &&
        isDataPanel(draft.base) &&
        findPanel(savedSpec, draft.base.id) === undefined
          ? withNewPanel(savedSpec, draft.base)
          : savedSpec
      const entry = findPanel(latestSpec, draft.panel.id)
      if (!entry) {
        setProblem({ kind: "gone" })
        return
      }
      if (!isEditablePanel(entry.panel)) {
        setProblem({
          kind: "failed",
          message: "This panel can no longer be edited in the latest version.",
        })
        return
      }
      onLatest({
        spec: latestSpec,
        version: latest.version.version,
        panel: entry.panel,
      })
    } catch (error) {
      setProblem({
        kind: "failed",
        message:
          error instanceof Error
            ? error.message
            : `${couldNotLoad("the latest version")}.`,
      })
    } finally {
      setApplying(false)
    }
  }

  function applyToLatest(acceptEmpty = false, replaced = false) {
    return withLatestPanel(({ spec: latestSpec, version: latestOf, panel }) =>
      submit(
        latestSpec,
        latestOf,
        rebasePanel(draft.base, draft.panel, panel),
        acceptEmpty,
        replaced
      )
    )
  }

  function reload() {
    return withLatestPanel(({ version: latestOf, panel }) =>
      dispatch({ type: "rebase", version: latestOf, panel })
    )
  }

  function save(onLatest: boolean, acceptEmpty = false) {
    if (onLatest) void applyToLatest(acceptEmpty)
    else submit(spec, draft.baseVersion, draft.panel, acceptEmpty)
  }

  const saving = saveState !== "idle"
  return {
    problem,
    forgetQuery: (ref: string) =>
      setProblem((current) => withoutQuery(current, ref)),
    saving,
    busy: saving || applying,
    ready: validate !== undefined && isComplete(draft.panel),
    save,
    reload,
  }
}
