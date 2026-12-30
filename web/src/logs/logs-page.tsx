import { useCallback, useEffect, useId, useMemo, useRef, useState } from "react"
import { useNavigate, useSearch } from "@tanstack/react-router"

import { loadProblemText } from "@/api/errors"
import { LoadProblem } from "@/components/load-problem"
import { useSourceMemory } from "@/datasources/datasource-memory"
import { NoDatasource } from "@/datasources/no-datasource"
import type { DatasourceStatus } from "@/datasources/queries"
import { SourceTitle } from "@/datasources/source-title"
import { UnknownSource } from "@/datasources/unknown-source"
import { useExploreSources } from "@/datasources/use-sources"
import type { PanelDataResponse } from "@/dashboards/queries"
import {
  pageStateOf,
  pagesByOffset,
  totalText,
  type PageSize,
} from "@/lib/paging"
import { couldNotLoad } from "@/lib/copy"
import { useDocumentTitle } from "@/lib/document-title"
import { liveRegionText } from "@/lib/live-region"
import { useAgentInfo } from "@/observebase/queries"

import { logsDraft, logsTitle } from "@/saved-searches/draft"
import { OpenSavedSearch } from "@/saved-searches/open-saved-search"
import { ExploreActions } from "@/saved-searches/explore-actions"
import { SaveSearchDialog } from "@/saved-searches/save-search-dialog"
import { exploreRange } from "@/lib/time"
import { ExplorerChat } from "@/signals/explorer-chat"

import { AddToActions, AddToPanel, useAddTo } from "./add-to"
import { useEditorMode } from "./use-editor-mode"
import { useLineDetail } from "./use-line-detail"
import { useLogTail } from "./use-log-tail"
import { openingQuery } from "./context-query"
import { shownError } from "./explore"
import { DetailDrawer } from "./detail-drawer"
import { FieldsAside, FieldsDrawer } from "./fields-aside"
import { FilterPills } from "./filter-pills"
import { hiddenLevels, levelsParam, parseLevels, pickLevel } from "./levels"
import { applyPills, decodePills } from "./pills"
import { defaultLanguage } from "./query-form"
import { unreadableKql } from "./query-problem"
import { QueryBar } from "./query-bar"
import { ResultSkeleton, ResultsSection } from "./results-section"
import { runPatch, searchAfter, type LogsSearch } from "./search"
import { useFocusQueryShortcut } from "./use-focus-query-shortcut"
import { isPlainResult } from "./plain-table"
import { VolumeStrip } from "./volume-strip"
import {
  LogsWorkspaceContext,
  useLogsResults,
  useLogsWorkspace,
  type LogsWorkspace,
} from "./workspace"

const routeId = "/_authed/_shell/logs/$datasourceUid"

type Update = LogsWorkspace["update"]

function useLogsSearch() {
  const search = useSearch({ from: routeId })
  const navigate = useNavigate({ from: "/logs/$datasourceUid" })
  const update = useCallback<Update>(
    (next, options) =>
      void navigate({
        search: (state) => searchAfter(state, next),
        ...(options?.replace === undefined ? {} : { replace: options.replace }),
      }),
    [navigate]
  )
  return { search, update }
}

export function LogsPage({ uid }: { uid: string }) {
  const { search, update } = useLogsSearch()
  const { sources, isPending, isError, error, refetch } =
    useExploreSources("logs")
  const agentLoading = useAgentInfo().isLoading
  const datasource = sources.find((candidate) => candidate.uid === uid)
  const rememberedUid = datasource?.uid
  useDocumentTitle(
    datasource
      ? `Logs / ${datasource.name} - Observebase`
      : "Logs - Observebase"
  )
  useEffect(() => {
    if (rememberedUid !== undefined) {
      useSourceMemory.getState().remember("logs", rememberedUid)
    }
  }, [rememberedUid])

  if (isPending || agentLoading) {
    return (
      <>
        <h1 className="sr-only">Logs</h1>
        <div className="appear-late">
          <ResultSkeleton />
        </div>
      </>
    )
  }
  if (isError) {
    return (
      <>
        <h1 className="sr-only">Logs</h1>
        <LoadProblem
          title={couldNotLoad("the datasources")}
          detail={loadProblemText(error)}
          retrying={false}
          onRetry={() => void refetch()}
        />
      </>
    )
  }
  if (sources.length === 0) {
    return (
      <>
        <h1 className="sr-only">Logs</h1>
        <NoDatasource framed title="No logs datasource is configured." />
      </>
    )
  }
  if (datasource === undefined) {
    return <UnknownSource kind="logs" uid={uid} />
  }
  return (
    <LogsWorkspaceView
      key={datasource.uid}
      datasource={datasource}
      search={search}
      update={update}
    />
  )
}

const notRunText = "Run a query first."
const failedRunText = "The query failed. Retry it or change it first."

function saveHint(savable: ReturnType<typeof logsDraft>): string | undefined {
  if (!("blocked" in savable)) return undefined
  return savable.blocked === "no-query"
    ? notRunText
    : "Filters are not applied: switch the query to KQL."
}

function useAnnouncement() {
  const [announcement, setAnnouncement] = useState({ text: "", count: 0 })
  const announce = (text: string) =>
    setAnnouncement((current) => ({ text, count: current.count + 1 }))
  return { announcement, announce }
}

function useQueryDraft(q: string | undefined, opening: string | undefined) {
  const [draft, setDraft] = useState(() => q ?? opening ?? "")
  const [seenQuery, setSeenQuery] = useState(q)
  if (seenQuery !== q) {
    setSeenQuery(q)
    if (q !== undefined) setDraft(q)
  }
  return [draft, setDraft] as const
}

function useQueryFocus() {
  const [focusTick, setFocusTick] = useState(0)
  const queryFocus = useRef<() => void>(() => {})
  useEffect(() => {
    if (focusTick > 0) queryFocus.current()
  }, [focusTick])

  const focusQuery = () => setFocusTick((tick) => tick + 1)
  useFocusQueryShortcut(focusQuery)

  const registerQueryFocus = useCallback((focus: () => void) => {
    queryFocus.current = focus
  }, [])
  return { focusQuery, registerQueryFocus }
}

function useLevels({
  search,
  update,
}: Pick<LogsWorkspace, "search" | "update">): LogsWorkspace["levels"] {
  const shownLevels = useMemo(() => parseLevels(search.levels), [search.levels])
  const hiddenLevelSet = useMemo(() => hiddenLevels(shownLevels), [shownLevels])
  return {
    shown: shownLevels,
    hidden: hiddenLevelSet,
    pick: (kind, additive) =>
      update(
        { levels: levelsParam(pickLevel(shownLevels, kind, additive)) },
        { replace: true }
      ),
    clear: () => update({ levels: undefined }, { replace: true }),
  }
}

function RunVolume() {
  const { datasource, effectiveQuery, range, results, tail } =
    useLogsWorkspace()
  if (effectiveQuery === undefined || tail.shown) return null
  if (results.data !== undefined && isPlainResult(results.data)) return null
  return (
    <VolumeStrip
      uid={datasource.uid}
      query={effectiveQuery}
      from={range.from}
      to={range.to}
    />
  )
}

function foundLines(
  { meta }: PanelDataResponse,
  type: string,
  { page, pageSize }: { page: number; pageSize: PageSize }
): string {
  const state = pageStateOf(meta.page, meta.rows, pagesByOffset(type), {
    page,
    pageSize,
    truncated: meta.truncated,
  })
  return totalText(state, "lines")
}

function actionBlockOf(q: string | undefined, runFailed: boolean) {
  if (q === undefined) return notRunText
  return runFailed ? failedRunText : undefined
}

function useAskedQuery(datasource: DatasourceStatus, search: LogsSearch) {
  const { type } = datasource
  const language = defaultLanguage(datasource)
  const { q, f: filters } = search
  const range = exploreRange({
    ...(search.from === undefined ? {} : { from: search.from }),
    ...(search.to === undefined ? {} : { to: search.to }),
  })
  const effectiveQuery = useMemo(
    () =>
      q === undefined || unreadableKql(q, type, language) !== null
        ? undefined
        : (applyPills(q, type, decodePills(filters), language) ?? q),
    [q, type, filters, language]
  )
  return { effectiveQuery, range }
}

function LogsWorkspaceView({
  datasource,
  search,
  update,
}: {
  datasource: DatasourceStatus
  search: LogsSearch
  update: Update
}) {
  const notRunId = useId()
  const uid = datasource.uid
  const type = datasource.type
  const language = defaultLanguage(datasource)
  const q = search.q
  const { effectiveQuery, range } = useAskedQuery(datasource, search)
  const describedBy = q === undefined ? notRunId : undefined
  const opening = openingQuery(type)
  const [draft, setDraft] = useQueryDraft(q, opening)
  const levels = useLevels({ search, update })
  const resultsScope = `${effectiveQuery ?? ""}|${range.from}|${range.to}`
  const adding = useAddTo()
  const { detail, trigger: detailTrigger } = useLineDetail(
    resultsScope,
    adding.close
  )
  const [saving, setSaving] = useState(false)
  const saveTrigger = useRef<HTMLButtonElement>(null)
  const savable = logsDraft({ uid, type, language, search, range })
  const { announcement, announce } = useAnnouncement()
  const editor = useEditorMode({ datasource, search, update })

  const { results, paging, rerun } = useLogsResults({
    datasource,
    query: effectiveQuery,
    search,
    range,
    update,
  })
  const runFailed = shownError(results) !== null && results.data === undefined
  const actionBlock = actionBlockOf(q, runFailed)
  const tail = useLogTail({
    uid,
    query: effectiveQuery,
    scope: resultsScope,
    results,
    page: paging.page,
    announce,
  })

  useEffect(() => {
    if (opening !== undefined && q === undefined) {
      update({ q: opening }, { replace: true })
    }
  }, [opening, q, update])

  const { focusQuery, registerQueryFocus } = useQueryFocus()

  function run(raw?: string, asked?: string, alongside?: Partial<LogsSearch>) {
    const text = (raw ?? draft).trim()
    if (text === "") return
    tail.leave()
    const next = runPatch({ text, current: search, asked, alongside })
    if (Object.keys(next).length === 0) rerun()
    else update(next)
  }

  const workspace: LogsWorkspace = {
    datasource,
    search,
    effectiveQuery,
    update,
    draft,
    setDraft,
    run,
    range,
    results,
    paging,
    tail,
    ...editor,
    announce,
    focusQuery,
    registerQueryFocus,
    levels,
    detail,
  }

  return (
    <LogsWorkspaceContext value={workspace}>
      <ExploreActions
        kind="logs"
        range={range}
        onRangeChange={(next) => {
          tail.leave()
          update(next)
        }}
        tail={{
          on: tail.on,
          blocked: tail.on ? undefined : actionBlock,
          toggle: () => (tail.on ? tail.stop() : tail.start()),
        }}
        saveBlocked={
          saveHint(savable) ?? (runFailed ? failedRunText : undefined)
        }
        {...(describedBy === undefined ? {} : { describedBy })}
        saveTrigger={saveTrigger}
        onSave={() => setSaving(true)}
      />
      <ExplorerChat
        search={search}
        update={update}
        view={{
          signal: "logs",
          datasourceUid: uid,
          datasourceType: type,
          queryLanguage: language,
          query: effectiveQuery,
          range,
          found:
            results.data === undefined || effectiveQuery === undefined
              ? null
              : foundLines(results.data, type, paging),
        }}
      />
      <div className="flex h-full min-h-0 flex-col gap-3">
        <h1 className="sr-only">Logs in {datasource.name}</h1>
        <SourceTitle kind="logs" source={datasource} />
        <OpenSavedSearch
          kind="logs"
          uid={uid}
          savedId={search.saved}
          draft={"draft" in savable ? savable.draft : undefined}
          onClose={() => update({ saved: undefined }, { replace: true })}
        />
        {q === undefined ? (
          <span id={notRunId} className="sr-only">
            Run a query first.
          </span>
        ) : null}
        <section
          aria-label="Query"
          className="flex flex-col rounded-card border bg-card"
        >
          <div className="px-4 pt-3">
            <QueryBar.ModeSwitch />
          </div>
          <QueryBar filters={<FilterPills />} />
        </section>
        <RunVolume />
        <div className="flex min-h-[34rem] min-w-0 flex-1 overflow-hidden rounded-card border bg-card narrow:min-h-[48rem]">
          <FieldsAside />
          <ResultsSection
            actions={
              <>
                <FieldsDrawer />
                <AddToActions
                  adding={adding}
                  blocked={actionBlock}
                  describedBy={describedBy}
                  onOpen={(target) => {
                    detail.select(null)
                    adding.setTarget(target)
                  }}
                />
              </>
            }
          />
        </div>
        <span role="status" className="sr-only">
          {liveRegionText(announcement.text, announcement.count)}
        </span>
      </div>
      {detail.selection ? (
        <DetailDrawer
          selection={detail.selection}
          tab={detail.tab}
          onTabChange={detail.setTab}
          onClose={() => detail.select(null)}
          trigger={detailTrigger}
          id={detail.drawerId}
        />
      ) : null}
      {"draft" in savable ? (
        <SaveSearchDialog
          draft={savable.draft}
          open={saving}
          onOpenChange={setSaving}
          finalFocus={() => saveTrigger.current ?? true}
          suggestedTitle={logsTitle(datasource.name, search.f)}
          onSaved={(saved) => update({ saved: saved.id }, { replace: true })}
        />
      ) : null}
      <AddToPanel adding={adding} />
    </LogsWorkspaceContext>
  )
}
