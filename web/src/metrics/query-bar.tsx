import {
  useEffect,
  useRef,
  useState,
  type KeyboardEvent,
  type ReactNode,
  type Ref,
  type RefObject,
} from "react"

import { AskAnswer, AskedFrom, AskProblem } from "@/ask/ask-result"
import { AskField } from "@/ask/ask-field"
import { askModeLabel, nextMode, type InputMode } from "@/ask/input-mode"
import { InputModeToggle } from "@/ask/input-mode-toggle"
import { useAsk } from "@/ask/use-ask"
import { useInputModeShortcut } from "@/ask/use-input-mode-shortcut"
import { Button } from "@/components/ui/button"
import { languageReference } from "@/datasources/sources"
import { isModEnter } from "@/lib/shortcuts"
import { cn } from "@/lib/utils"
import { MetricsBrowser } from "@/panel-editor/metrics-browser"
import { useAgentInfo } from "@/observebase/queries"
import { CodeEditor, type CodeEditorHandle } from "@/query-editor/code-editor"
import type { LintResult } from "@/query-editor/server-lint"

import { syntaxProblem } from "./problems"
import { SyntaxProblemView } from "./syntax-problem"
import { useMetricsWorkspace } from "./workspace"

const modeLabels: Record<InputMode, string> = {
  ask: askModeLabel,
  builder: "Builder",
  code: "PromQL",
}
const modes: readonly InputMode[] = ["code", "ask"]

type Workspace = ReturnType<typeof useMetricsWorkspace>

function LanguageReference({
  datasource,
}: {
  datasource: Workspace["datasource"]
}) {
  const reference = languageReference("metrics", datasource)
  return reference === null ? null : (
    <a
      href={reference.url}
      target="_blank"
      rel="noreferrer"
      className="self-start text-xs underline underline-offset-3"
    >
      {reference.label}
    </a>
  )
}

function questionThatRan({ q, ask }: Workspace["search"]): string | null {
  return q !== undefined && ask !== undefined ? ask : null
}

function useQueryFocus(
  asking: boolean,
  askField: RefObject<HTMLTextAreaElement | null>,
  editor: RefObject<CodeEditorHandle | null>
) {
  const { registerQueryFocus } = useMetricsWorkspace()
  useEffect(() => {
    registerQueryFocus(() => {
      if (asking) askField.current?.focus()
      else editor.current?.focusAt(Number.MAX_SAFE_INTEGER)
    })
  }, [asking, registerQueryFocus, askField, editor])
}

function useSyntaxGate(draft: string) {
  const [lint, setLint] = useState<LintResult | null>(null)
  const [blocked, setBlocked] = useState<string | null>(null)
  return {
    problem: blocked === draft ? syntaxProblem(lint, draft) : null,
    setLint,
    maySubmit: () => {
      const valid = syntaxProblem(lint, draft) === null
      setBlocked(valid ? null : draft)
      return valid
    },
  }
}

function AskArea({
  ask,
  fieldRef,
}: {
  ask: ReturnType<typeof useAsk>
  fieldRef: Ref<HTMLTextAreaElement>
}) {
  return (
    <>
      <AskField
        ref={fieldRef}
        value={ask.question}
        onChange={ask.setQuestion}
        onAsk={ask.ask}
        pending={ask.asking}
        onCancel={ask.cancel}
      />
      {ask.answer === null ? null : <AskAnswer answer={ask.answer} />}
    </>
  )
}

function RanQuestion({
  ask,
  onWriteAgain,
}: {
  ask: ReturnType<typeof useAsk>
  onWriteAgain: () => void
}) {
  if (ask.fromQuestion === null) return null
  return (
    <AskedFrom
      question={ask.fromQuestion}
      onWriteAgain={() => {
        ask.askAgain()
        onWriteAgain()
      }}
    />
  )
}

function QueryActions({
  asking,
  browsing,
  onToggleBrowsing,
  onEditCode,
  canRun,
  onRun,
  children,
}: {
  asking: boolean
  browsing: boolean
  onToggleBrowsing: () => void
  onEditCode: () => void
  canRun: boolean
  onRun: () => void
  children: ReactNode
}) {
  return (
    <div className="flex flex-wrap items-center justify-end gap-x-3 gap-y-2 border-t px-4 py-2.5">
      {asking ? null : (
        <Button
          type="button"
          variant="outline"
          size="sm"
          aria-expanded={browsing}
          className="mr-auto narrow:h-11"
          onClick={onToggleBrowsing}
        >
          {browsing ? "Hide metrics" : "Browse metrics"}
        </Button>
      )}
      {children}
      {asking ? (
        <Button
          type="button"
          variant="ghost"
          size="sm"
          className="narrow:h-11"
          onClick={onEditCode}
        >
          Edit as PromQL
        </Button>
      ) : null}
      <Button
        type="button"
        variant={asking ? "outline" : "default"}
        size="sm"
        disabled={!canRun}
        title={canRun ? "Run query" : "Write a query first."}
        aria-keyshortcuts="Control+Enter Meta+Enter"
        className="narrow:h-11"
        onClick={onRun}
      >
        Run query
      </Button>
    </div>
  )
}

export function QueryBar() {
  const {
    datasource,
    search,
    draft,
    setDraft,
    run,
    range,
    inputMode,
    setInputMode,
    focusQuery,
  } = useMetricsWorkspace()
  const agentAvailable = useAgentInfo().data?.available === true
  const editorRef = useRef<CodeEditorHandle>(null)
  const askFieldRef = useRef<HTMLTextAreaElement>(null)
  const answeredQuery = useRef<string | null>(null)
  const { problem, setLint, maySubmit } = useSyntaxGate(draft)
  const [browsing, setBrowsing] = useState(false)
  const empty = draft.trim() === ""

  const ask = useAsk({
    uid: datasource.uid,
    signal: "metrics",
    range,
    ran: search.q ?? "",
    typed: draft,
    initialQuestion: search.ask,
    initialFromQuestion: questionThatRan(search),
    onResume: () => setInputMode("ask", false),
    onAnswer: (drafted, question) => {
      answeredQuery.current = drafted.query
      setDraft(drafted.query)
      run(drafted.query, question)
    },
    onCannotTranslate: () => switchMode("code", false),
  })
  const asking = inputMode === "ask"
  const answered = ask.answer !== null || ask.fromQuestion !== null
  const editorShown = !asking || answered

  function switchMode(next: InputMode, remember = true) {
    if (next === inputMode) return
    setInputMode(next, remember)
    focusQuery()
  }

  useInputModeShortcut(() => switchMode(nextMode(inputMode, agentAvailable)))

  useQueryFocus(asking, askFieldRef, editorRef)

  function onDraftChange(next: string) {
    setDraft(next)
    if (asking && ask.answer !== null && next !== answeredQuery.current) {
      setInputMode("code", false)
    }
  }

  function submit() {
    if (empty) return
    ask.clearProblem()
    if (!maySubmit()) return
    editorRef.current?.closeCompletions()
    run()
  }

  function onKeyDown(event: KeyboardEvent<HTMLDivElement>) {
    if (!isModEnter(event) || event.nativeEvent.isComposing) return
    event.preventDefault()
    event.stopPropagation()
    submit()
  }

  return (
    <>
      <div className="px-4 pt-3">
        <InputModeToggle
          mode={inputMode}
          modes={modes}
          labels={modeLabels}
          agentAvailable={agentAvailable}
          onChange={(next) => switchMode(next)}
        />
      </div>
      <div className="flex flex-col gap-2.5 px-4 pt-3 pb-4">
        {asking ? <AskArea ask={ask} fieldRef={askFieldRef} /> : null}
        {ask.problem !== null ? <AskProblem problem={ask.problem} /> : null}
        {browsing && !asking ? (
          <MetricsBrowser
            datasourceUid={datasource.uid}
            datasourceType={datasource.type}
            onInsert={(plan) => editorRef.current?.editAtCursor(plan)}
          />
        ) : null}
        {editorShown ? (
          <div
            onKeyDownCapture={onKeyDown}
            className={cn(
              "[&>div]:bg-background",
              asking && "[&_.cm-editor]:max-h-44!"
            )}
          >
            <CodeEditor
              value={draft}
              onChange={onDraftChange}
              datasource={{ type: datasource.type, uid: datasource.uid }}
              readOnly={false}
              ariaLabel="PromQL query"
              onLint={setLint}
              editorRef={editorRef}
            />
          </div>
        ) : null}
        {problem === null || !editorShown ? null : (
          <SyntaxProblemView problem={problem} />
        )}
        {asking ? null : <LanguageReference datasource={datasource} />}
      </div>
      {editorShown ? (
        <QueryActions
          asking={asking}
          browsing={browsing}
          onToggleBrowsing={() => setBrowsing((open) => !open)}
          onEditCode={() => switchMode("code")}
          canRun={!empty}
          onRun={submit}
        >
          {asking ? null : (
            <RanQuestion ask={ask} onWriteAgain={() => switchMode("ask")} />
          )}
        </QueryActions>
      ) : null}
    </>
  )
}
