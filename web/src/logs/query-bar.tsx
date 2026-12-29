import {
  useEffect,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent,
  type ReactNode,
  type Ref,
  type RefObject,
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
import { Button } from "@/components/ui/button"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"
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
import { canBuild } from "./builder"
import {
  exploreErrorText,
  retryHelps,
  shownError,
  sourceUnavailable,
} from "./explore"
import { ExploreFailure } from "./explore-failure"
import { isDiscoverUrl } from "./discover-url"
import { LogLabelBrowser } from "./label-browser"
import {
  DiscoverNote,
  LanguageReference,
  ProblemCaret,
  UnknownFields,
} from "./query-notes"
import { useDiscoverImport } from "./use-discover-import"
import { withFilter } from "./query-filters"
import {
  defaultLanguage,
  editableQuery,
  formLabels,
  formOf,
  withForm,
} from "./query-form"
import { unreadableKql, type QueryProblem } from "./query-problem"
import { QueryProblemCard } from "./query-problem-card"
import { isSearchFamily, queryModeLabel } from "./search"
import { useLogsWorkspace } from "./workspace"
import { isRecord } from "@/lib/parse"

const builderBlockedText = "The builder cannot show this query. Edit it as KQL."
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

function RunFailure({ search }: { search: boolean }) {
  const { datasource, results } = useLogsWorkspace()
  const queryClient = useQueryClient()
  const error = shownError(results)
  if (error === null) return null
  const good = lastGoodRun(queryClient, datasource.uid)
  const text = exploreErrorText(error, datasource.name)
  return (
    <ExploreFailure
      text={
        good === null
          ? text
          : `${sentence(text)} The last good run was ${formatDateTime(good.at)}, ${good.rows.toLocaleString("en")} ${search ? "hits" : "lines"}.`
      }
      onRetry={retryHelps(error) ? () => void results.refetch() : undefined}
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

function useCompletionNames(): string[] | undefined {
  const { datasource, search: urlSearch, range, results } = useLogsWorkspace()
  const { uid, type } = datasource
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
  return names.data?.labels
}

function useBarAsk(
  bar: ReturnType<typeof useBarMode>,
  switchMode: (next: InputMode, remember?: boolean) => void
) {
  const {
    datasource,
    search: urlSearch,
    range,
    draft,
    setDraft,
    run,
    mode,
    setMode,
  } = useLogsWorkspace()
  const answeredQuery = useRef<string | null>(null)
  const ask = useAsk({
    uid: datasource.uid,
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

  return { ask, ran, onDraftChange }
}

function useQueryProblem(search: boolean) {
  const { datasource, search: urlSearch, draft } = useLogsWorkspace()
  const { type } = datasource
  const language = defaultLanguage(datasource)
  const [blocked, setBlocked] = useState<string | null>(null)
  const problem = useMemo<QueryProblem | null>(() => {
    if (!search || (blocked !== draft && urlSearch.q !== draft)) return null
    return unreadableKql(draft, type, language)
  }, [search, blocked, draft, urlSearch.q, type, language])

  function check(): boolean {
    const readable = unreadableKql(draft, type, language) === null
    setBlocked(readable ? null : draft)
    return readable
  }

  return { problem, check }
}

function LabelRegion({
  onPick,
}: {
  onPick: (label: string, value: string) => void
}) {
  const { datasource } = useLogsWorkspace()
  const labelsRef = useRef<HTMLDivElement>(null)
  useEffect(() => labelsRef.current?.focus(), [])
  return (
    <div
      ref={labelsRef}
      tabIndex={-1}
      aria-label="Label browser"
      role="region"
      className="outline-none"
    >
      <LogLabelBrowser
        datasourceUid={datasource.uid}
        datasourceType={datasource.type}
        onPick={onPick}
      />
    </div>
  )
}

function LanguagePicker({ problem }: { problem: QueryProblem | null }) {
  const { datasource, draft, setDraft, run } = useLogsWorkspace()
  const language = defaultLanguage(datasource)
  return (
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
        value={formOf(draft, language)}
        onValueChange={(next) => {
          if (next !== null) setDraft(withForm(draft, next, language))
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
  )
}

type Ask = ReturnType<typeof useBarAsk>["ask"]
type Discover = ReturnType<typeof useDiscoverImport>

function AskPart({
  ask,
  fieldRef,
  search,
  discover,
}: {
  ask: Ask
  fieldRef: Ref<HTMLTextAreaElement>
  search: boolean
  discover: Discover
}) {
  function onAsk(question: string) {
    if (search && isDiscoverUrl(question)) discover.importLink(question)
    else ask.ask(question)
  }

  return (
    <>
      <div onPasteCapture={discover.onPaste}>
        <AskField
          ref={fieldRef}
          value={ask.question}
          onChange={ask.setQuestion}
          onAsk={onAsk}
          pending={ask.asking}
          onCancel={ask.cancel}
        />
      </div>
      {ask.answer !== null ? <AskAnswer answer={ask.answer} /> : null}
    </>
  )
}

function QueryEditor({
  asking,
  problem,
  discover,
  completionNames,
  lint,
  onLint,
  editorRef,
  onChange,
  onSubmit,
}: {
  asking: boolean
  problem: QueryProblem | null
  discover: Discover
  completionNames: string[] | undefined
  lint: LintResult | null
  onLint: (lint: LintResult | null) => void
  editorRef: Ref<CodeEditorHandle>
  onChange: (next: string) => void
  onSubmit: () => void
}) {
  const { datasource, draft } = useLogsWorkspace()
  const { uid, type } = datasource

  function onEditorKeyDown(event: KeyboardEvent<HTMLDivElement>) {
    if (!isModEnter(event) || event.nativeEvent.isComposing) return
    event.preventDefault()
    event.stopPropagation()
    onSubmit()
  }

  return (
    <div className="flex flex-col gap-1">
      <div
        onKeyDownCapture={onEditorKeyDown}
        onPasteCapture={discover.onPaste}
        className={cn(
          "[&>div]:bg-background",
          asking && "[&_.cm-editor]:max-h-44!"
        )}
      >
        <CodeEditor
          value={draft}
          onChange={onChange}
          datasource={{ type, uid }}
          readOnly={false}
          ariaLabel={`${queryModeLabel(datasource)} query`}
          onLint={onLint}
          editorRef={editorRef}
          {...(completionNames === undefined ? {} : { completionNames })}
        />
      </div>
      {problem !== null ? <ProblemCaret problem={problem} /> : null}
      {discover.note === null ? null : (
        <DiscoverNote note={discover.note} onDismiss={discover.dismiss} />
      )}
      <UnknownFields lint={lint} completionNames={completionNames} />
      {asking ? null : <LanguageReference />}
    </div>
  )
}

function BarActions({
  shown,
  ask,
  languages,
  onMode,
  onSubmit,
}: {
  shown: InputMode
  ask: Ask
  languages: ReactNode
  onMode: (next: InputMode) => void
  onSubmit: () => void
}) {
  const { datasource, draft } = useLogsWorkspace()
  const emptyDraft = draft.trim() === ""

  function askAgain() {
    ask.askAgain()
    onMode("ask")
  }

  return (
    <div className="ml-auto flex flex-wrap items-center justify-end gap-2">
      <span
        data-slot="language"
        className="flex items-center gap-2 empty:hidden"
      >
        {languages}
      </span>
      {shown === "ask" ? (
        <Button
          type="button"
          variant="ghost"
          size="sm"
          className="narrow:h-11"
          onClick={() => onMode("code")}
        >
          Edit as {queryModeLabel(datasource)}
        </Button>
      ) : ask.fromQuestion === null ? null : (
        <AskedFrom question={ask.fromQuestion} onWriteAgain={askAgain} />
      )}
      <Button
        type="button"
        variant={shown === "ask" ? "outline" : "default"}
        size="sm"
        disabled={emptyDraft}
        title={emptyDraft ? "Write a query first." : "Run query"}
        aria-keyshortcuts="Control+Enter Meta+Enter"
        className="narrow:h-11"
        onClick={onSubmit}
      >
        Run query
      </Button>
    </div>
  )
}

function useBarFocus(shown: InputMode) {
  const { registerQueryFocus } = useLogsWorkspace()
  const editorRef = useRef<CodeEditorHandle>(null)
  const askFieldRef = useRef<HTMLTextAreaElement>(null)
  useEffect(() => {
    registerQueryFocus(() => {
      if (shown === "ask") askFieldRef.current?.focus()
      else editorRef.current?.focusAt(Number.MAX_SAFE_INTEGER)
    })
  }, [shown, registerQueryFocus])

  return { editorRef, askFieldRef }
}

function useLabelPick(editorRef: RefObject<CodeEditorHandle | null>) {
  const { datasource, draft, setDraft, mode, setMode } = useLogsWorkspace()
  const { type } = datasource

  function pickLabel(label: string, value: string) {
    if (mode === "ask") setMode("code", false)
    const text = matcherInsert(type, label, value)
    if (type === "loki" && draft.trim() === "") {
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

  return pickLabel
}

export function QueryBar({ filters }: { filters?: ReactNode }) {
  const { datasource, draft, run, focusQuery } = useLogsWorkspace()
  const bar = useBarMode()
  const { shown, search, builderAvailable, agentAvailable } = bar
  const { editorRef, askFieldRef } = useBarFocus(shown)
  const pickLabel = useLabelPick(editorRef)
  const [lint, setLint] = useState<LintResult | null>(null)
  const { problem, check } = useQueryProblem(search)
  const discover = useDiscoverImport(search)
  const emptyDraft = draft.trim() === ""
  const completionNames = useCompletionNames()

  function switchMode(next: InputMode, remember = true) {
    if (next === shown) return
    bar.select(next, remember)
    focusQuery()
  }

  const { ask, ran, onDraftChange } = useBarAsk(bar, switchMode)
  const builderInBar = shown === "builder" && search
  const labelsShown = shown === "builder" && datasource.type === "loki"
  const toolbarShown = shown !== "ask" || ran
  const editorShown = toolbarShown && !builderInBar

  useInputModeShortcut(() =>
    switchMode(nextMode(shown, agentAvailable, builderAvailable))
  )

  function submit() {
    if (emptyDraft) return
    ask.clearProblem()
    if (check()) run()
  }

  function fixWithAsk(question: string) {
    ask.setQuestion(question)
    switchMode("ask")
  }

  return (
    <>
      <div className="flex flex-col gap-2.5 px-4 pt-3 pb-4">
        <div data-slot="builder" className="empty:hidden">
          {builderInBar ? <BuilderBar /> : null}
        </div>
        {shown === "ask" ? (
          <AskPart
            ask={ask}
            fieldRef={askFieldRef}
            search={search}
            discover={discover}
          />
        ) : null}
        {ask.problem !== null ? <AskProblem problem={ask.problem} /> : null}
        {labelsShown ? <LabelRegion onPick={pickLabel} /> : null}
        {editorShown ? (
          <QueryEditor
            asking={shown === "ask"}
            problem={problem}
            discover={discover}
            completionNames={completionNames}
            lint={lint}
            onLint={setLint}
            editorRef={editorRef}
            onChange={onDraftChange}
            onSubmit={submit}
          />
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
        {problem === null ? <RunFailure search={search} /> : null}
      </div>
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2 border-t px-4 py-2.5 empty:hidden">
        {filters}
        {toolbarShown ? (
          <BarActions
            shown={shown}
            ask={ask}
            languages={
              search && !builderInBar ? (
                <LanguagePicker problem={problem} />
              ) : null
            }
            onMode={switchMode}
            onSubmit={submit}
          />
        ) : null}
      </div>
    </>
  )
}

QueryBar.ModeSwitch = ModeSwitch

function rowsOf(data: unknown): number | undefined {
  if (!isRecord(data) || !isRecord(data.meta)) return undefined
  return typeof data.meta.rows === "number" ? data.meta.rows : undefined
}
