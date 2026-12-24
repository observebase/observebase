import {
  useEffect,
  useMemo,
  useRef,
  useState,
  type ClipboardEvent,
  type KeyboardEvent,
  type ReactNode,
} from "react"
import { useQuery, useQueryClient } from "@tanstack/react-query"
import { Link } from "@tanstack/react-router"

import { AskAnswer, AskedFrom, AskProblem } from "@/ask/ask-result"
import { exploreKeys } from "@/api/keys"
import { AskField } from "@/ask/ask-field"
import { askModeLabel, nextMode, type InputMode } from "@/ask/input-mode"
import { InputModeToggle } from "@/ask/input-mode-toggle"
import { useAsk } from "@/ask/use-ask"
import { useInputModeShortcut } from "@/ask/use-input-mode-shortcut"
import { StatusLabel } from "@/components/status-label"
import { Button } from "@/components/ui/button"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"
import {
  Tooltip,
  TooltipContent,
  TooltipTrigger,
} from "@/components/ui/tooltip"
import { languageReference } from "@/datasources/sources"
import { matcherInsert } from "@/panel-editor/insert-text"
import { labelNamesQuery } from "@/panel-editor/queries"
import { formatDateTime } from "@/lib/time"
import { isModEnter } from "@/lib/shortcuts"
import { useAfterMainQuery } from "@/lib/use-after-main-query"
import { cn } from "@/lib/utils"
import { useAgentInfo } from "@/observebase/queries"
import { CodeEditor, type CodeEditorHandle } from "@/query-editor/code-editor"
import { insertPlan } from "@/query-editor/edit-plan"
import type { LintResult } from "@/query-editor/server-lint"

import { BuilderBar } from "./builder-bar"
import {
  canBuild,
  equivalentField,
  withRenamedField,
  withoutField,
} from "./builder"
import { typeName } from "./datasource-picker"
import {
  exploreErrorText,
  retryHelps,
  shownError,
  sourceUnavailable,
} from "./explore"
import { ExploreFailure } from "./explore-failure"
import {
  DiscoverUrlError,
  importDiscoverUrl,
  importSummary,
  isDiscoverUrl,
} from "./discover-url"
import { LogLabelBrowser } from "./label-browser"
import { withFilter } from "./query-filters"
import { decodePills, encodePills, mergePills, unpinnedCleared } from "./pills"
import {
  carriedQuery,
  defaultLanguage,
  editableQuery,
  formLabels,
  formOf,
  withForm,
} from "./query-form"
import { unreadableKql, type QueryProblem } from "./query-problem"
import { QueryProblemCard } from "./query-problem-card"
import { isSearchFamily, queryModeLabel, type LogsSearch } from "./search"
import { useLogsWorkspace } from "./workspace"
import { isRecord } from "@/lib/parse"

const builderBlockedText = "The builder cannot show this query. Edit it as KQL."
const unknownFieldMessage = /^unknown field "([^"]*)"/
const formItems = (["kql", "lucene", "dsl"] as const).map((value) => ({
  value,
  label: formLabels[value],
}))

function useBarMode() {
  const { datasource, draft, mode, setMode, labels } = useLogsWorkspace()
  const agentAvailable = useAgentInfo().data?.available === true
  const type = datasource.type
  const editable = editableQuery(draft, defaultLanguage(datasource))
  const search = isSearchFamily(type)
  const builderOffered = type !== "clickhouse"
  const builderAvailable = search ? canBuild(editable) : type === "loki"
  const modes: InputMode[] = builderOffered
    ? ["builder", "code", "ask"]
    : ["code", "ask"]
  let shown: InputMode = mode
  if (type === "loki") {
    shown = mode === "ask" ? "ask" : labels.open ? "builder" : "code"
  } else if (mode === "builder" && !builderAvailable) {
    shown = "code"
  }

  function available(candidate: InputMode): boolean {
    if (candidate === "ask") return agentAvailable
    if (candidate === "builder") return builderAvailable
    return true
  }

  function select(next: InputMode, remember = true) {
    if (!available(next)) return
    if (type === "loki") {
      if (next === "builder") {
        labels.setOpen(true)
        if (mode === "ask") setMode("code", remember)
        return
      }
      if (next === "code") labels.setOpen(false)
    }
    if (next !== mode) setMode(next, remember)
  }

  return {
    type,
    search,
    shown,
    modes,
    agentAvailable,
    builderAvailable,
    available,
    select,
  }
}

function ModeSwitch() {
  const { datasource, focusQuery } = useLogsWorkspace()
  const { search, shown, modes, agentAvailable, available, select } =
    useBarMode()
  const labels: Record<InputMode, string> = {
    builder: "Builder",
    code: queryModeLabel(datasource),
    ask: askModeLabel,
  }

  return (
    <InputModeToggle
      mode={shown}
      modes={modes}
      labels={labels}
      agentAvailable={agentAvailable}
      blocked={
        search && !available("builder")
          ? { builder: builderBlockedText }
          : undefined
      }
      onChange={select}
      onChosen={focusQuery}
    />
  )
}

function lastGoodRun(
  queryClient: ReturnType<typeof useQueryClient>,
  uid: string
): { at: number; rows: number } | null {
  let best: { at: number; rows: number } | null = null
  for (const query of queryClient
    .getQueryCache()
    .findAll({ queryKey: exploreKeys.queries(uid) })) {
    const rows = rowsOf(query.state.data)
    if (query.state.status !== "success" || rows === undefined) continue
    if (best === null || query.state.dataUpdatedAt > best.at) {
      best = { at: query.state.dataUpdatedAt, rows }
    }
  }
  return best
}

function sentence(text: string): string {
  return /[.!?]$/.test(text) ? text : `${text}.`
}

function RunFailure({
  uid,
  search,
  error,
  source,
  onRetry,
}: {
  uid: string
  search: boolean
  error: unknown
  source: string
  onRetry: () => void
}) {
  const queryClient = useQueryClient()
  const good = lastGoodRun(queryClient, uid)
  const text = exploreErrorText(error, source)
  return (
    <ExploreFailure
      text={
        good === null
          ? text
          : `${sentence(text)} The last good run was ${formatDateTime(good.at)}, ${good.rows.toLocaleString("en")} ${search ? "hits" : "lines"}.`
      }
      onRetry={retryHelps(error) ? onRetry : undefined}
      action={
        sourceUnavailable(error) ? (
          <Link
            to="/datasources"
            className="text-xs whitespace-nowrap underline underline-offset-3"
          >
            Check the datasource
          </Link>
        ) : null
      }
    />
  )
}

export function QueryBar({ filters }: { filters?: ReactNode }) {
  const {
    datasource,
    search: urlSearch,
    update,
    range,
    draft,
    setDraft,
    run,
    mode,
    setMode,
    focusQuery,
    registerQueryFocus,
    results,
  } = useLogsWorkspace()
  const uid = datasource.uid
  const type = datasource.type
  const language = defaultLanguage(datasource)
  const modeLabel = queryModeLabel(datasource)
  const reference = languageReference("logs", datasource)
  const bar = useBarMode()
  const { shown, search, builderAvailable, agentAvailable } = bar
  const editorRef = useRef<CodeEditorHandle>(null)
  const askFieldRef = useRef<HTMLTextAreaElement>(null)
  const labelsRef = useRef<HTMLDivElement>(null)
  const answeredQuery = useRef<string | null>(null)
  const labelsWereShown = useRef(false)
  const [blocked, setBlocked] = useState<string | null>(null)
  const [lint, setLint] = useState<LintResult | null>(null)
  const [discoverNote, setDiscoverNote] = useState<string | null>(null)
  const emptyDraft = draft.trim() === ""
  const failure = shownError(results)
  const form = formOf(draft, language)
  const { ready: linesAnswered } = useAfterMainQuery(
    results,
    JSON.stringify([uid, urlSearch.q, range.from, range.to])
  )
  const names = useQuery({
    ...labelNamesQuery(
      uid,
      type === "clickhouse"
        ? { table: "otel_logs" }
        : { from: range.from, to: range.to }
    ),
    enabled: linesAnswered || urlSearch.q === undefined,
  })
  const completionNames = names.data?.labels

  function switchMode(next: InputMode, remember = true) {
    if (next === shown) return
    bar.select(next, remember)
    focusQuery()
  }

  const ask = useAsk({
    uid,
    signal: "logs",
    range,
    ran: urlSearch.q ?? "",
    typed: draft,
    initialQuestion: urlSearch.ask,
    initialFromQuestion:
      urlSearch.q !== undefined && urlSearch.ask !== undefined
        ? urlSearch.ask
        : null,
    onResume: () => bar.select("ask", false),
    onAnswer: (drafted, question) => {
      answeredQuery.current = drafted.query
      setDraft(drafted.query)
      run(drafted.query, question)
    },
    onCannotTranslate: () => switchMode("code", false),
  })
  const answered = ask.answer !== null || ask.fromQuestion !== null
  const ran = answered || urlSearch.q !== undefined
  const builderInBar = shown === "builder" && search
  const labelsShown = shown === "builder" && type === "loki"
  const editorShown = shown === "ask" ? ran : !builderInBar
  const toolbarShown = shown === "ask" ? ran : true

  const problem = useMemo<QueryProblem | null>(() => {
    if (!search || (blocked !== draft && urlSearch.q !== draft)) return null
    return unreadableKql(draft, type, language)
  }, [search, blocked, draft, urlSearch.q, type, language])

  useInputModeShortcut(() =>
    switchMode(nextMode(shown, agentAvailable, builderAvailable))
  )

  useEffect(() => {
    registerQueryFocus(() => {
      if (shown === "ask") askFieldRef.current?.focus()
      else editorRef.current?.focusAt(Number.MAX_SAFE_INTEGER)
    })
  }, [shown, registerQueryFocus])

  useEffect(() => {
    if (labelsShown && !labelsWereShown.current) labelsRef.current?.focus()
    labelsWereShown.current = labelsShown
  }, [labelsShown])

  function onDraftChange(next: string) {
    setDraft(next)
    if (
      mode === "ask" &&
      ask.answer !== null &&
      next !== answeredQuery.current
    ) {
      setMode("code", false)
    }
  }

  function submit() {
    if (emptyDraft) return
    ask.clearProblem()
    if (unreadableKql(draft, type, language) !== null) {
      setBlocked(draft)
      return
    }
    setBlocked(null)
    run()
  }

  function onEditorKeyDown(event: KeyboardEvent<HTMLDivElement>) {
    if (!isModEnter(event) || event.nativeEvent.isComposing) return
    event.preventDefault()
    event.stopPropagation()
    submit()
  }

  function importLink(text: string) {
    if (mode === "ask") setMode("code", false)
    let imported: ReturnType<typeof importDiscoverUrl>
    try {
      imported = importDiscoverUrl(text)
    } catch (error) {
      if (!(error instanceof DiscoverUrlError)) throw error
      setDiscoverNote("That Discover link could not be read.")
      return
    }
    const kept = decodePills(urlSearch.f)
    const merged = mergePills(
      imported.q === undefined ? kept : unpinnedCleared(kept),
      imported.pills
    )
    const next: Partial<LogsSearch> = {}
    if (imported.from !== undefined) next.from = imported.from
    if (imported.to !== undefined) next.to = imported.to
    if (imported.cols !== undefined) next.cols = imported.cols.join(",")
    if (imported.pills.length > 0 && "pills" in merged) {
      next.f = encodePills(merged.pills)
    }
    if (imported.q !== undefined) {
      const query = carriedQuery(imported.q, "kql", language)
      setDraft(query)
      run(query, undefined, next)
    } else {
      update(next)
    }
    setDiscoverNote(
      "blocked" in merged
        ? `${importSummary(imported)} ${merged.blocked}.`
        : importSummary(imported)
    )
  }

  function onEditorPaste(event: ClipboardEvent<HTMLDivElement>) {
    if (!search) return
    const text = event.clipboardData.getData("text/plain")
    if (!isDiscoverUrl(text)) return
    event.preventDefault()
    event.stopPropagation()
    importLink(text)
  }

  function onAsk(question: string) {
    if (search && isDiscoverUrl(question)) importLink(question)
    else ask.ask(question)
  }

  function pickLabel(label: string, value: string) {
    if (mode === "ask") setMode("code", false)
    const text = matcherInsert(type, label, value)
    if (type === "loki" && emptyDraft) {
      setDraft(`{${text}}`)
      return
    }
    const inSelector =
      type === "loki"
        ? withFilter(draft, "loki", "loki-stream", label, value, false)
        : null
    if (inSelector !== null) setDraft(inSelector)
    else if (editorRef.current === null) setDraft(draft + text)
    else editorRef.current.editAtCursor(insertPlan(text))
  }

  function askAgain() {
    ask.askAgain()
    switchMode("ask")
  }

  function fixWithAsk(question: string) {
    ask.setQuestion(question)
    switchMode("ask")
  }

  const unknownFields =
    lint?.status === "ok" && lint.query === draft
      ? lint.items.flatMap((item) => {
          const field = unknownFieldMessage.exec(item.message)?.[1]
          return field === undefined ? [] : [field]
        })
      : []

  const runButton = (
    <Button
      type="button"
      variant={shown === "ask" ? "outline" : "default"}
      size="sm"
      disabled={emptyDraft}
      title={emptyDraft ? "Write a query first." : "Run query"}
      aria-keyshortcuts="Control+Enter Meta+Enter"
      className="narrow:h-11"
      onClick={submit}
    >
      Run query
    </Button>
  )

  return (
    <>
      <div className="flex flex-col gap-2.5 px-4 pt-3 pb-4">
        <div data-slot="builder" className="empty:hidden">
          {builderInBar ? <BuilderBar /> : null}
        </div>
        {shown === "ask" ? (
          <div onPasteCapture={onEditorPaste}>
            <AskField
              ref={askFieldRef}
              value={ask.question}
              onChange={ask.setQuestion}
              onAsk={onAsk}
              pending={ask.asking}
              onCancel={ask.cancel}
            />
          </div>
        ) : null}
        {shown === "ask" && ask.answer !== null ? (
          <AskAnswer answer={ask.answer} />
        ) : null}
        {ask.problem !== null ? <AskProblem problem={ask.problem} /> : null}
        {labelsShown && editorShown ? (
          <div
            ref={labelsRef}
            tabIndex={-1}
            aria-label="Label browser"
            role="region"
            className="outline-none"
          >
            <LogLabelBrowser
              datasourceUid={uid}
              datasourceType={type}
              onPick={pickLabel}
            />
          </div>
        ) : null}
        {editorShown ? (
          <div className="flex flex-col gap-1">
            <div
              onKeyDownCapture={onEditorKeyDown}
              onPasteCapture={onEditorPaste}
              className={cn(
                "[&>div]:bg-background",
                shown === "ask" && "[&_.cm-editor]:max-h-44!"
              )}
            >
              <CodeEditor
                value={draft}
                onChange={onDraftChange}
                datasource={{ type, uid }}
                readOnly={false}
                ariaLabel={`${modeLabel} query`}
                onLint={setLint}
                editorRef={editorRef}
                {...(completionNames === undefined ? {} : { completionNames })}
              />
            </div>
            {problem !== null ? (
              <div role="status" className="flex flex-col gap-0.5">
                <pre className="m-0 font-mono text-xs text-destructive">
                  {problem.caret}
                </pre>
                <p className="text-xs text-muted-foreground">
                  Nothing ran. Checked by the KQL parser before {typeName(type)}{" "}
                  is asked
                </p>
              </div>
            ) : null}
            {discoverNote === null ? null : (
              <p
                role="status"
                className="flex items-center gap-2 text-xs text-muted-foreground"
              >
                {discoverNote}
                <Button
                  type="button"
                  variant="link"
                  size="xs"
                  onClick={() => setDiscoverNote(null)}
                >
                  Dismiss
                </Button>
              </p>
            )}
            {unknownFields.map((field) => (
              <UnknownField
                key={field}
                field={field}
                index={datasource.index}
                onRemove={() => {
                  const next = withoutField(draft, field)
                  if (next !== null) setDraft(next)
                }}
                removable={withoutField(draft, field) !== null}
                replacement={
                  withoutField(draft, field) === null
                    ? null
                    : equivalentField(field, completionNames ?? [])
                }
                onReplace={(name) => {
                  const next = withRenamedField(draft, field, name)
                  if (next !== null) setDraft(next)
                }}
              />
            ))}
            {shown === "ask" || reference === null ? null : (
              <a
                href={reference.url}
                target="_blank"
                rel="noreferrer"
                className="self-start text-xs underline underline-offset-3"
              >
                {reference.label}
              </a>
            )}
          </div>
        ) : null}
        <div data-slot="query-problem" className="empty:hidden">
          {problem !== null ? (
            <QueryProblemCard
              problem={problem}
              text={draft}
              agentAvailable={agentAvailable}
              onFixWithAsk={fixWithAsk}
            />
          ) : null}
        </div>
        {failure !== null && problem === null ? (
          <RunFailure
            uid={uid}
            search={search}
            error={failure}
            source={datasource.name}
            onRetry={() => void results.refetch()}
          />
        ) : null}
      </div>
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2 border-t px-4 py-2.5 empty:hidden">
        {filters}
        {toolbarShown ? (
          <div className="ml-auto flex flex-wrap items-center justify-end gap-2">
            <span
              data-slot="language"
              className="flex items-center gap-2 empty:hidden"
            >
              {search && !builderInBar ? (
                <>
                  {problem?.luceneSwitch === true ? (
                    <Button
                      type="button"
                      variant="link"
                      size="xs"
                      onClick={() => {
                        const next = withForm(draft, "lucene", language)
                        setDraft(next)
                        run(next)
                      }}
                    >
                      Switch to Lucene
                    </Button>
                  ) : null}
                  <Select
                    items={formItems}
                    value={form}
                    onValueChange={(next) => {
                      if (next !== null)
                        setDraft(withForm(draft, next, language))
                    }}
                  >
                    <SelectTrigger size="sm" aria-label="Language">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent alignItemWithTrigger={false} align="end">
                      {formItems.map((item) => (
                        <SelectItem key={item.value} value={item.value}>
                          {item.label}
                        </SelectItem>
                      ))}
                    </SelectContent>
                  </Select>
                </>
              ) : null}
            </span>
            {shown !== "ask" && ask.fromQuestion !== null ? (
              <AskedFrom question={ask.fromQuestion} onWriteAgain={askAgain} />
            ) : null}
            {shown === "ask" ? (
              <Button
                type="button"
                variant="ghost"
                size="sm"
                className="narrow:h-11"
                onClick={() => switchMode("code")}
              >
                Edit as {modeLabel}
              </Button>
            ) : null}
            {runButton}
          </div>
        ) : null}
      </div>
    </>
  )
}

function UnknownField({
  field,
  index,
  removable,
  onRemove,
  replacement,
  onReplace,
}: {
  field: string
  index: string | undefined
  removable: boolean
  onRemove: () => void
  replacement: string | null
  onReplace: (name: string) => void
}) {
  return (
    <p className="flex flex-wrap items-center gap-2 text-xs">
      <StatusLabel tone="warning">
        {field} is not in the {index ?? "data view"} mapping
      </StatusLabel>
      {replacement === null ? null : (
        <Button
          type="button"
          variant="link"
          size="xs"
          onClick={() => onReplace(replacement)}
        >
          Use {replacement}
        </Button>
      )}
      {removable ? (
        <Tooltip>
          <TooltipTrigger
            render={
              <Button
                type="button"
                variant="link"
                size="xs"
                onClick={onRemove}
              />
            }
          >
            Remove this clause
          </TooltipTrigger>
          <TooltipContent>Removes every clause on {field}</TooltipContent>
        </Tooltip>
      ) : null}
    </p>
  )
}

QueryBar.ModeSwitch = ModeSwitch

function rowsOf(data: unknown): number | undefined {
  if (!isRecord(data) || !isRecord(data.meta)) return undefined
  return typeof data.meta.rows === "number" ? data.meta.rows : undefined
}
