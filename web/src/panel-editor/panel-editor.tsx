import {
  useCallback,
  useEffect,
  useImperativeHandle,
  useMemo,
  useReducer,
  useRef,
  useState,
  type Ref,
  type RefObject,
} from "react"

import type { Selections } from "@/api/keys"
import { ScrollPane } from "@/components/scroll-pane"
import { datasourceTypeOf, useDatasources } from "@/datasources/queries"
import { datasourceRefType, resolveDatasourceRef, type Dashboard } from "@/spec"

import { AskAgent } from "./ask-agent"
import { changeSummary, panelChanges } from "./changes"
import { draftReducer, startDraft, type EditablePanel } from "./draft"
import { restoreBackup, useDraftBackup } from "./draft-backup"
import { useDraftTitles } from "./draft-title"
import { EditorFooter } from "./editor-footer"
import { JsonView, type LeaveGuard } from "./json-view"
import { PreviewSection, type PreviewTarget } from "./preview-section"
import { saveBlockedText } from "./save-blocked"
import type { ResolveDatasource } from "./query-row"
import { rejectedQueryLines, type Problem } from "./save-problem"
import { SettingsColumn } from "./settings-column"

import type { EditorTarget } from "./editor-target"
import { KeptChanges, SaveNotices } from "./editor-notices"
import { QueriesColumn, useMetricsBrowser } from "./queries-column"
import { useNewerVersion } from "./use-newer-version"
import { usePanelSave } from "./use-panel-save"

export type { BlockTarget, DashboardTarget, PanelsSave } from "./editor-target"

export type EditorView = "editor" | "json"

export type ViewGuard = {
  request: (view: EditorView) => void
  guardLeave: (leave: () => void, stay?: () => void) => void
}

type Props = {
  target: EditorTarget
  spec: Dashboard
  panel: EditablePanel
  version: number
  readOnly: boolean
  view: EditorView
  focusFirstQuery: boolean
  onViewChange: (view: EditorView) => void
  viewGuardRef: Ref<ViewGuard>
  timeRange: { from?: string; to?: string }
  selections: Selections | null
  onDirtyChange: (dirty: boolean) => void
  onSaved: () => void
  onOpenLatest: () => void
  onDiscard: () => void
}

const savingText = "Saving and running this panel's queries."
const readOnlyAskReason = "Open the latest version to ask the agent."

const leaveNow: LeaveGuard = (leave) => leave()

function scopeOf(target: EditorTarget): string {
  return target.kind === "dashboard"
    ? target.dashboardId
    : `observation:${target.observationId}:${target.blockId ?? "new"}`
}

function usePreviewTarget(target: EditorTarget, version: number) {
  const onBlock = target.kind === "block"
  const dashboardId = onBlock ? "" : target.dashboardId
  const observationId = onBlock ? target.observationId : ""
  const blockId = onBlock ? target.blockId : null
  return useMemo<PreviewTarget>(
    () =>
      onBlock
        ? { kind: "block", observationId, blockId }
        : { kind: "dashboard", dashboardId, version },
    [onBlock, observationId, blockId, dashboardId, version]
  )
}

function useDatasourceResolver(
  spec: Dashboard,
  selections: Selections | null
): ResolveDatasource {
  const datasources = useDatasources()
  return useMemo<ResolveDatasource>(
    () => (ref) => ({
      uid: resolveDatasourceRef(ref, selections ?? {}) ?? ref,
      type: datasourceRefType(ref, spec.variables ?? [], (uid) =>
        datasourceTypeOf(datasources.data, uid)
      ),
    }),
    [selections, spec.variables, datasources.data]
  )
}

function useInlineErrors() {
  const [refs, setRefs] = useState<ReadonlySet<string>>(() => new Set())
  const setInlineError = useCallback((ref: string, shown: boolean) => {
    setRefs((current) => {
      if (current.has(ref) === shown) return current
      const next = new Set(current)
      if (shown) next.add(ref)
      else next.delete(ref)
      return next
    })
  }, [])
  return { refs, setInlineError }
}

function useShownDraftTitle({ id, title }: EditablePanel) {
  const showDraftTitle = useDraftTitles((state) => state.show)
  useEffect(() => {
    showDraftTitle(id, title)
  }, [showDraftTitle, id, title])
  useEffect(() => () => showDraftTitle(id, undefined), [showDraftTitle, id])
}

function usePanelDraft({
  target,
  panel,
  version,
  onDirtyChange,
}: Pick<Props, "target" | "panel" | "version" | "onDirtyChange">) {
  const [draft, dispatch] = useReducer(draftReducer, undefined, () =>
    startDraft(version, panel)
  )
  const changes = useMemo(
    () => panelChanges(draft.base, draft.panel),
    [draft.base, draft.panel]
  )
  const dirty = changes.length > 0
  const backup = useDraftBackup(scopeOf(target), draft, dirty)

  if (!dirty && version !== draft.baseVersion) {
    dispatch({ type: "rebase", version, panel })
  }

  useEffect(() => {
    onDirtyChange(dirty)
  }, [dirty, onDirtyChange])
  useEffect(() => () => onDirtyChange(false), [onDirtyChange])

  return { draft, dispatch, changes, backup }
}

function useViewGuard(
  viewGuardRef: Ref<ViewGuard>,
  view: EditorView,
  onViewChange: (view: EditorView) => void
) {
  const jsonGuard = useRef<LeaveGuard>(null)
  useImperativeHandle(viewGuardRef, () => {
    const guarded = (leave: () => void, stay?: () => void) =>
      view === "json" ? (jsonGuard.current ?? leaveNow)(leave, stay) : leave()
    return {
      request: (next) => {
        if (next !== view) guarded(() => onViewChange(next))
      },
      guardLeave: guarded,
    }
  }, [view, onViewChange])
  return jsonGuard
}

function useRejectedQueries(
  problem: Problem | null,
  bodyRef: RefObject<HTMLDivElement | null>
) {
  const issuesByQuery = useMemo(() => rejectedQueryLines(problem), [problem])
  useEffect(() => {
    if (issuesByQuery.size === 0) return
    bodyRef.current
      ?.querySelector('[role="alert"]')
      ?.scrollIntoView({ block: "nearest" })
  }, [issuesByQuery, bodyRef])
  return issuesByQuery
}

function askBlockedReason(readOnly: boolean, busy: boolean): string | null {
  if (readOnly) return readOnlyAskReason
  return busy ? savingText : null
}

function footerSummaryOf(
  target: EditorTarget,
  blocked: string | null,
  changes: ReturnType<typeof panelChanges>
): string {
  if (blocked !== null) return blocked
  const summary = changeSummary(changes)
  const outcome =
    target.kind === "block"
      ? target.outcome
      : target.propose
        ? "An editor merges your change"
        : null
  return outcome === null ? summary : `${summary}. ${outcome}`
}

function saveLabelOf(target: EditorTarget, newer: number): string {
  if (target.kind === "block") return target.saveLabel
  if (target.propose) return "Propose change"
  if (newer > 0) return `Save my changes as version ${newer + 1}`
  return `Save as version ${target.latestVersion + 1}`
}

export default function PanelEditor({
  target,
  spec,
  panel,
  version,
  readOnly,
  view,
  focusFirstQuery,
  onViewChange,
  viewGuardRef,
  timeRange,
  selections,
  onDirtyChange,
  onSaved,
  onOpenLatest,
  onDiscard,
}: Props) {
  const dashboard = target.kind === "dashboard" ? target : null
  const previewTarget = usePreviewTarget(target, version)
  const { draft, dispatch, changes, backup } = usePanelDraft({
    target,
    panel,
    version,
    onDirtyChange,
  })
  const resolveDatasource = useDatasourceResolver(spec, selections)
  const [jsonValid, setJsonValid] = useState(true)
  const [note, setNote] = useState("")
  const [noteOpen, setNoteOpen] = useState(false)
  const browser = useMetricsBrowser()
  const { problem, forgetQuery, saving, busy, ready, save, reload } =
    usePanelSave({
      target,
      spec,
      version,
      panel,
      draft,
      dispatch,
      note,
      resolveDatasource,
      onSaved,
    })
  const jsonGuard = useViewGuard(viewGuardRef, view, onViewChange)
  const noticeRef = useRef<HTMLDivElement>(null)
  const bodyRef = useRef<HTMLDivElement>(null)

  const newest = useNewerVersion({
    target,
    version,
    draft,
    problem,
    saving,
    readOnly,
    noticeRef,
  })

  const issuesByQuery = useRejectedQueries(problem, bodyRef)
  const [runBlocked, setRunBlocked] = useState(false)
  const inlineErrors = useInlineErrors()
  useShownDraftTitle(draft.panel)

  const blockedText = saveBlockedText({
    deleted: dashboard?.deleted ?? false,
    jsonBlocked: view === "json" && !jsonValid,
    runBlocked,
  })
  const locked = readOnly || busy
  const canSave = ready && changes.length > 0 && !locked && blockedText === null
  const onLatest = newest.newer > 0

  function restoreKept() {
    const { kept } = backup
    backup.drop()
    if (kept) {
      dispatch({ type: "replace", panel: restoreBackup(kept, draft.panel) })
    }
  }

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <ScrollPane
        ref={bodyRef}
        className="@container flex flex-1 flex-col gap-4 px-4 py-3.5"
      >
        {backup.kept ? (
          <KeptChanges onRestore={restoreKept} onDrop={backup.drop} />
        ) : null}
        <PreviewSection
          target={previewTarget}
          spec={spec}
          baseVersion={draft.baseVersion}
          base={draft.base}
          draft={draft.panel}
          timeRange={timeRange}
          selections={selections}
          onSaveBlockedChange={setRunBlocked}
          inlineErrorRefs={inlineErrors.refs}
        />
        {dashboard === null ? null : (
          <div className={view === "editor" ? "contents" : "hidden"}>
            <AskAgent
              dashboardId={dashboard.dashboardId}
              version={draft.baseVersion}
              draft={draft.panel}
              dispatch={dispatch}
              blockedReason={askBlockedReason(readOnly, busy)}
            />
          </div>
        )}
        {view === "editor" ? (
          <div className="grid grid-cols-[minmax(0,1fr)_220px] items-start gap-5 @max-[34rem]:grid-cols-1">
            <QueriesColumn
              spec={spec}
              draft={draft}
              dispatch={dispatch}
              locked={locked}
              resolveDatasource={resolveDatasource}
              issuesByQuery={issuesByQuery}
              onQueryRemoved={forgetQuery}
              onInlineErrorChange={inlineErrors.setInlineError}
              focusFirst={focusFirstQuery}
              browser={browser}
            />
            <SettingsColumn
              draft={draft.panel}
              dispatch={dispatch}
              readOnly={locked}
              onOpenJson={() => onViewChange("json")}
            />
          </div>
        ) : (
          <JsonView
            spec={spec}
            draft={draft.panel}
            dispatch={dispatch}
            readOnly={locked}
            onValidityChange={setJsonValid}
            leaveGuardRef={jsonGuard}
          />
        )}
      </ScrollPane>
      {readOnly ? null : (
        <SaveNotices
          problem={problem}
          newest={newest}
          noticeRef={noticeRef}
          spec={spec}
          panelId={draft.panel.id}
          onReload={() => void reload()}
          onRetry={() => save(onLatest)}
          onSaveAnyway={() => save(onLatest, true)}
        />
      )}
      <EditorFooter
        summary={footerSummaryOf(target, blockedText, changes)}
        noteOpen={noteOpen}
        note={note}
        onNoteOpen={dashboard === null ? undefined : () => setNoteOpen(true)}
        onNoteChange={setNote}
        saving={busy}
        canSave={canSave}
        saveLabel={saveLabelOf(target, newest.newer)}
        onSave={() => save(onLatest)}
        onDiscard={onDiscard}
        readOnly={readOnly}
        onOpenLatest={onOpenLatest}
        status={busy ? savingText : null}
      />
    </div>
  )
}
