import {
  useEffect,
  useId,
  useRef,
  useState,
  type KeyboardEvent,
  type Ref,
} from "react"
import { useQuery, useQueryClient } from "@tanstack/react-query"
import { Link, useNavigate, useSearch } from "@tanstack/react-router"

import { AskedFrom, AskProblem } from "@/ask/ask-result"
import { loadProblemText } from "@/api/errors"
import { exploreKeys } from "@/api/keys"
import { AskField } from "@/ask/ask-field"
import type { InputMode } from "@/ask/input-mode"
import { InputModeToggle } from "@/ask/input-mode-toggle"
import { useAsk } from "@/ask/use-ask"
import { useInputModeShortcut } from "@/ask/use-input-mode-shortcut"
import { LoadProblem } from "@/components/load-problem"
import { StatusLabel } from "@/components/status-label"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { useSourceMemory } from "@/datasources/datasource-memory"
import { NoDatasource } from "@/datasources/no-datasource"
import type { DatasourceStatus } from "@/datasources/queries"
import { SourceTitle } from "@/datasources/source-title"
import { UnknownSource } from "@/datasources/unknown-source"
import { useExploreSources } from "@/datasources/use-sources"
import { foldersQuery } from "@/folders/queries"
import { couldNotLoad } from "@/lib/copy"
import { useDocumentTitle } from "@/lib/document-title"
import { isModEnter } from "@/lib/shortcuts"
import { tracesLink } from "@/lib/links"
import { cn } from "@/lib/utils"
import { useAgentInfo } from "@/observebase/queries"
import type { CodeEditorHandle } from "@/query-editor/code-editor"
import { saveBlockedText, tracesDraft } from "@/saved-searches/draft"
import { OpenSavedSearch } from "@/saved-searches/open-saved-search"
import { SaveSearchDialog } from "@/saved-searches/save-search-dialog"
import { ExploreActions } from "@/saved-searches/explore-actions"
import { ExplorerChat } from "@/signals/explorer-chat"
import { useLeaveAskOnSavedOpen } from "@/saved-searches/saved-open"

import { traceSearchFromAnswer } from "./ask-answer"
import {
  askAfterSubmit,
  changesQuery,
  linkWithoutPage,
  repeatsSearch,
  searchRange,
  traceFormText,
  type TraceSearch,
} from "./search"
import { isRelativeRange, liveBlockedText } from "./live-refresh"
import { traceFilterChips } from "./trace-filters"
import {
  ResultSkeleton,
  TraceResults,
  type UpdateSearch,
} from "./trace-results"
import { TraceSearchForm } from "./trace-search-form"
import { useTraceInputMode } from "./trace-input-mode"
import { traceSqlSearch, traceSqlStart } from "./trace-sql"
import { TraceSqlEditor, TraceSqlResults } from "./trace-sql-view"

type FocusRequest = { target: InputMode; count: number }

function useTraceSearch() {
  const search = useSearch({ from: "/_authed/_shell/traces/$datasourceUid" })
  const navigate = useNavigate({ from: "/traces/$datasourceUid" })
  const update: UpdateSearch = (next, options) =>
    void navigate({
      search: (state) => ({ ...state, page: undefined, ...next }),
      ...(options?.replace === undefined ? {} : { replace: options.replace }),
    })
  return { search, update }
}

export function TracesPage({ uid }: { uid: string }) {
  const { search, update } = useTraceSearch()
  const { sources, isPending, isError, error, refetch } =
    useExploreSources("traces")
  const agentLoading = useAgentInfo().isLoading
  const datasource = sources.find((candidate) => candidate.uid === uid)
  const rememberedUid = datasource?.uid
  useDocumentTitle(
    datasource
      ? `Traces / ${datasource.name} - Observebase`
      : "Traces - Observebase"
  )
  useEffect(() => {
    if (rememberedUid !== undefined) {
      useSourceMemory.getState().remember("traces", rememberedUid)
    }
  }, [rememberedUid])
  const range = searchRange(search)
  const folders = useQuery(foldersQuery())
  const saveBlocked = saveBlockedText(folders.data)
  const [saving, setSaving] = useState(false)
  const [live, setLive] = useState(false)
  const saveTrigger = useRef<HTMLButtonElement>(null)
  if (live && !isRelativeRange(range)) setLive(false)

  if (isPending || agentLoading) {
    return (
      <>
        <h1 className="sr-only">Traces</h1>
        <div className="appear-late">
          <ResultSkeleton />
        </div>
      </>
    )
  }
  if (isError) {
    return (
      <>
        <h1 className="sr-only">Traces</h1>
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
        <h1 className="sr-only">Traces</h1>
        <NoDatasource framed title="No traces datasource is configured." />
      </>
    )
  }
  if (datasource === undefined) {
    return (
      <UnknownSource kind="traces" uid={uid}>
        <ul className="mb-4 flex flex-col gap-1 text-13">
          {sources.map((source) => (
            <li key={source.uid}>
              <Link
                {...tracesLink(source.uid)}
                className="underline underline-offset-3"
              >
                Open {source.name}
              </Link>
            </li>
          ))}
        </ul>
      </UnknownSource>
    )
  }

  const draft = tracesDraft({
    uid: datasource.uid,
    search,
    range,
  })

  return (
    <div className="flex flex-col gap-3">
      <h1 className="sr-only">Traces in {datasource.name}</h1>
      <OpenSavedSearch
        kind="traces"
        uid={datasource.uid}
        savedId={search.saved}
        draft={draft}
        onClose={() => update({ saved: undefined }, { replace: true })}
      />
      <ExploreActions
        kind="traces"
        range={range}
        onRangeChange={update}
        tail={{
          on: live,
          blocked: isRelativeRange(range) ? undefined : liveBlockedText,
          toggle: () => setLive(!live),
        }}
        saveTrigger={saveTrigger}
        saveBlocked={saveBlocked}
        shareHref={
          datasource.type === "tempo"
            ? linkWithoutPage(window.location.href)
            : window.location.href
        }
        onSave={() => setSaving(true)}
      />
      <ExplorerChat
        search={search}
        update={update}
        view={{
          signal: "traces",
          datasourceUid: datasource.uid,
          datasourceType: datasource.type,
          query: search.q,
          range,
          count: null,
        }}
      />
      <SaveSearchDialog
        draft={draft}
        open={saving}
        onOpenChange={setSaving}
        finalFocus={() => saveTrigger.current ?? true}
      />
      <TraceSearchWorkspace
        key={datasource.uid}
        datasource={datasource}
        search={search}
        update={update}
        live={live}
      />
    </div>
  )
}

function useQueryFocus(clickhouse: boolean) {
  const [request, setRequest] = useState<FocusRequest | null>(null)
  const askFieldRef = useRef<HTMLTextAreaElement>(null)
  const serviceRef = useRef<HTMLInputElement>(null)
  const sqlRef = useRef<CodeEditorHandle>(null)

  useEffect(() => {
    if (request === null) return
    if (request.target === "ask") askFieldRef.current?.focus()
    else if (request.target === "code" && clickhouse)
      sqlRef.current?.focusAt(Number.MAX_SAFE_INTEGER)
    else serviceRef.current?.focus()
  }, [request, clickhouse])

  function focusNext(target: InputMode) {
    setRequest((current) => ({ target, count: (current?.count ?? 0) + 1 }))
  }

  return { askFieldRef, serviceRef, sqlRef, focusNext }
}

function TraceSearchWorkspace({
  datasource,
  search,
  update,
  live,
}: {
  datasource: DatasourceStatus
  search: TraceSearch
  update: UpdateSearch
  live: boolean
}) {
  const queryClient = useQueryClient()
  const uid = datasource.uid
  const type = datasource.type
  const clickhouse = type === "clickhouse"
  const range = searchRange(search)
  const agent = useAgentInfo()
  const agentAvailable = agent.data?.available === true
  const inputMode = useTraceInputMode({ type, search, agentAvailable })
  const { shown, formMode } = inputMode
  const { askFieldRef, serviceRef, sqlRef, focusNext } =
    useQueryFocus(clickhouse)
  const [timesLeftAsk, setTimesLeftAsk] = useState(0)
  const ask = useAsk({
    uid,
    signal: "traces",
    range,
    ran: traceFormText(search),
    typed: String(timesLeftAsk),
    initialQuestion: search.ask,
    initialFromQuestion: search.ask ?? null,
    onResume: () => inputMode.select("ask", false),
    onAnswer: (drafted, question) =>
      update({ ...traceSearchFromAnswer(drafted, type), ask: question }),
    onCannotTranslate: () => {
      inputMode.select(formMode, false)
      focusNext(formMode)
    },
  })

  function switchMode(next: InputMode) {
    if (next === shown) return
    if (next !== "ask") setTimesLeftAsk((times) => times + 1)
    inputMode.select(next)
    focusNext(next)
  }

  useInputModeShortcut(() => switchMode(inputMode.following()))
  useLeaveAskOnSavedOpen(shown, (_, remember) =>
    inputMode.select(
      clickhouse && search.q === undefined ? "builder" : "code",
      remember
    )
  )

  function runSearch(next: Partial<TraceSearch>) {
    ask.clearProblem()
    if (repeatsSearch(search, next)) {
      void queryClient.invalidateQueries({ queryKey: exploreKeys.source(uid) })
    } else {
      update(next)
    }
  }

  function askAgain() {
    ask.askAgain()
    switchMode("ask")
  }

  const answered = search.ask !== undefined

  const askRow = shown === "ask"
  const sqlRow = inputMode.sqlShown

  return (
    <>
      <SourceTitle
        kind="traces"
        source={datasource}
        {...(inputMode.language === undefined
          ? {}
          : { language: inputMode.language })}
      />
      <section
        aria-label="Query"
        className="flex flex-col rounded-card border bg-card"
      >
        <div
          className={cn(
            "flex items-start gap-2 px-4 pt-3 narrow:flex-col narrow:items-stretch",
            askRow && !answered && "pb-3"
          )}
        >
          <InputModeToggle
            mode={shown}
            modes={inputMode.modes}
            labels={inputMode.labels}
            agentAvailable={agentAvailable}
            onChange={switchMode}
          />
          {askRow ? (
            <div className="min-w-0 flex-1">
              <AskField
                ref={askFieldRef}
                value={ask.question}
                onChange={ask.setQuestion}
                onAsk={ask.ask}
                pending={ask.asking}
                onCancel={ask.cancel}
              />
            </div>
          ) : null}
        </div>
        {askRow && answered ? (
          <WrittenQuery
            answer={ask.answer}
            chips={traceFilterChips(type, search)}
            onEdit={() => switchMode(formMode)}
          />
        ) : null}
        {sqlRow ? (
          <TraceSqlEditor
            key={search.q ?? ""}
            datasource={datasource}
            initial={traceSqlStart(search)}
            editorRef={sqlRef}
            onRun={(query) => runSearch(traceSqlSearch(query))}
          />
        ) : null}
        {askRow || sqlRow ? null : (
          <FormQuery
            datasource={datasource}
            search={search}
            serviceRef={serviceRef}
            onSubmit={runSearch}
            onWriteAgain={
              answered || ask.problem !== null ? askAgain : undefined
            }
          />
        )}
        {ask.problem !== null ? (
          <div className="border-t px-4 py-2.5">
            <AskProblem problem={ask.problem} />
          </div>
        ) : null}
      </section>
      <SearchResults
        datasource={datasource}
        search={search}
        update={update}
        live={live}
        onQueryChange={(next, options) => {
          inputMode.select(formMode, false)
          update({ ask: undefined, ...next }, options)
        }}
      />
    </>
  )
}

function SearchResults({
  datasource,
  search,
  update,
  live,
  onQueryChange,
}: {
  datasource: DatasourceStatus
  search: TraceSearch
  update: UpdateSearch
  live: boolean
  onQueryChange: UpdateSearch
}) {
  if (datasource.type === "clickhouse" && search.q !== undefined) {
    return (
      <TraceSqlResults
        datasource={datasource}
        query={search.q}
        search={search}
        onPage={(page) => update({ page })}
        onPageSize={(size) => update({ page_size: size })}
        live={live}
      />
    )
  }
  return (
    <TraceResults
      datasource={datasource}
      search={search}
      update={(next, options) => {
        if (changesQuery(next)) onQueryChange(next, options)
        else update(next, options)
      }}
      live={live}
    />
  )
}

function WrittenQuery({
  answer,
  chips,
  onEdit,
}: {
  answer: ReturnType<typeof useAsk>["answer"]
  chips: ReturnType<typeof traceFilterChips>
  onEdit: () => void
}) {
  const explanation = answer?.explanation ?? ""
  return (
    <div className="flex flex-wrap items-start justify-between gap-x-3 gap-y-1 pt-2 pr-3 pb-2.5 pl-4">
      <div className="flex min-w-0 flex-1 flex-col gap-1.5">
        <div className="flex min-w-0 flex-wrap items-center gap-x-2.5 gap-y-1.5">
          {explanation !== "" ? (
            <p className="text-xs text-muted-foreground">{explanation}</p>
          ) : null}
          {chips.length > 0 ? (
            <div
              role="group"
              aria-label="The query Ask wrote"
              className="flex flex-wrap gap-1.5"
            >
              {chips.map((chip) => (
                <Badge
                  key={chip.key}
                  variant="outline"
                  className="gap-1.5 bg-muted/50"
                >
                  <span className="text-muted-foreground">{chip.label}</span>
                  {chip.value !== "" ? (
                    <span className="font-mono">{chip.value}</span>
                  ) : null}
                </Badge>
              ))}
            </div>
          ) : null}
        </div>
        {answer?.warnings.map((warning) => (
          <p key={warning} className="text-xs">
            <StatusLabel tone="warning">{warning}</StatusLabel>
          </p>
        ))}
      </div>
      <Button
        type="button"
        variant="ghost"
        size="sm"
        className="narrow:h-11"
        onClick={onEdit}
      >
        Edit the query
      </Button>
    </div>
  )
}

function submitOnModEnter(event: KeyboardEvent<HTMLDivElement>) {
  if (!isModEnter(event) || event.nativeEvent.isComposing) return
  event.preventDefault()
  event.currentTarget.querySelector("form")?.requestSubmit()
}

function FormQuery({
  datasource,
  search,
  serviceRef,
  onSubmit,
  onWriteAgain,
}: {
  datasource: DatasourceStatus
  search: TraceSearch
  serviceRef: Ref<HTMLInputElement>
  onSubmit: (next: Partial<TraceSearch>) => void
  onWriteAgain: (() => void) | undefined
}) {
  const formId = useId()
  return (
    <>
      <div className="px-4 pt-3 pb-4" onKeyDownCapture={submitOnModEnter}>
        <TraceSearchForm
          key={JSON.stringify([
            search.service,
            search.span,
            search.min,
            search.max,
            search.errors,
            search.q,
            search.ask,
          ])}
          id={formId}
          type={datasource.type}
          uid={datasource.uid}
          value={search}
          onSubmit={(next) =>
            onSubmit({ ...next, ask: askAfterSubmit(search, next) })
          }
          serviceRef={serviceRef}
        />
      </div>
      <div className="flex flex-wrap items-center gap-3 border-t px-4 py-2.5">
        <Button
          type="submit"
          form={formId}
          size="sm"
          className="narrow:h-11"
          aria-keyshortcuts="Control+Enter Meta+Enter"
        >
          Search traces
        </Button>
        <AskedFrom question={search.ask} onWriteAgain={onWriteAgain} />
      </div>
    </>
  )
}
