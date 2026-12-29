import {
  useEffect,
  useId,
  useImperativeHandle,
  useRef,
  useState,
  type Ref,
} from "react"
import { CheckIcon, XIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Skeleton } from "@/components/ui/skeleton"
import { useDatasources } from "@/datasources/queries"
import { cn } from "@/lib/utils"
import { CodeEditor, type CodeEditorHandle } from "@/query-editor/code-editor"
import { lineAndColumn } from "@/query-editor/line-column"
import type { LintResult } from "@/query-editor/server-lint"
import type { DatasourceVariable, PanelQuery } from "@/spec"

import { queryChanged } from "./changes"
import { DatasourceSelect } from "./datasource-select"
import { CheckboxField } from "./field-controls"
import { keyed } from "./keyed"

export const maxQueryLength = 20000
const maxLegendLength = 200
const validText =
  "Syntax is valid. The preview runs the query. Errors show under the line that has them."

const emptyText =
  "This query is empty. The draft cannot be saved until it has one."

function hasCoarsePointer() {
  return window.matchMedia("(pointer: coarse)").matches
}

export type ResolveDatasource = (ref: string) => {
  uid: string
  type: string | undefined
}

type Props = {
  autoFocus: boolean
  refName: string
  query: PanelQuery
  baseQuery: PanelQuery | undefined
  panelDatasource: string
  datasourceVariables: readonly DatasourceVariable[]
  resolveDatasource: ResolveDatasource
  readOnly: boolean
  issues: readonly string[]
  onChange: (query: string) => void
  onLegendChange: (legend: string) => void
  onDatasourceChange: (uid: string | null) => void
  exemplarsOffered: boolean
  onExemplarChange: (exemplar: boolean) => void
  onRemove: () => void
  canRemove: boolean
  onFocus: () => void
  onInlineErrorChange: (ref: string, shown: boolean) => void
  editorRef: Ref<CodeEditorHandle>
}

function hasLintError(lint: LintResult | null) {
  return (
    lint?.status === "ok" &&
    lint.items.some((item) => item.severity === "error")
  )
}

function currentLint(lint: LintResult | null, query: string) {
  return lint?.query === query ? lint : null
}

function Diagnostics({
  lint,
  query,
}: {
  lint: LintResult | null
  query: string
}) {
  if (query.trim() === "")
    return <p className="text-muted-foreground">{emptyText}</p>
  const current = currentLint(lint, query)
  if (current?.status === "unavailable") {
    return <p className="text-muted-foreground">{current.message}</p>
  }
  if (current?.status !== "ok") return null
  if (current.items.length > 0) {
    return (
      <ul className="sr-only">
        {keyed(current.items, (item) => `${item.from} ${item.message}`).map(
          ({ key, item }) => {
            const { line, column } = lineAndColumn(current.query, item.from)
            return (
              <li key={key}>
                {item.severity === "error" ? "Error" : "Warning"}:{" "}
                {item.message} (line {line}, column {column})
              </li>
            )
          }
        )}
      </ul>
    )
  }
  return (
    <p className="flex items-center gap-1.5 text-muted-foreground">
      <CheckIcon
        aria-hidden="true"
        className="size-[13px] text-status-ok"
        strokeWidth={2.4}
      />
      {validText}
    </p>
  )
}

function changeMarker(
  baseQuery: PanelQuery | undefined,
  query: PanelQuery
): string | null {
  if (baseQuery === undefined) return "New"
  return queryChanged(baseQuery, query) ? "Changed" : null
}

function editorDatasource({ uid, type }: ReturnType<ResolveDatasource>) {
  return type === undefined ? { uid } : { uid, type }
}

export function QueryRow({
  autoFocus,
  refName,
  query,
  baseQuery,
  panelDatasource,
  datasourceVariables,
  resolveDatasource,
  readOnly,
  issues,
  onChange,
  onLegendChange,
  onDatasourceChange,
  exemplarsOffered,
  onExemplarChange,
  onRemove,
  canRemove,
  onFocus,
  onInlineErrorChange,
  editorRef,
}: Props) {
  const legendId = useId()
  const datasources = useDatasources()
  const resolved = resolveDatasource(query.datasource ?? panelDatasource)
  const editor = useRef<CodeEditorHandle>(null)
  useImperativeHandle(
    editorRef,
    () => ({
      focusAt: (from) => editor.current?.focusAt(from),
      closeCompletions: () => editor.current?.closeCompletions(),
      editAtCursor: (plan) => editor.current?.editAtCursor(plan),
    }),
    []
  )
  const [lint, setLint] = useState<LintResult | null>(null)
  const inlineError = hasLintError(currentLint(lint, query.query))
  useEffect(() => {
    onInlineErrorChange(refName, inlineError)
    return () => onInlineErrorChange(refName, false)
  }, [refName, inlineError, onInlineErrorChange])
  const marker = changeMarker(baseQuery, query)
  const tooLong = Array.from(query.query).length > maxQueryLength

  return (
    <div
      role="group"
      aria-label={`Query ${refName}`}
      className="flex flex-col gap-1.5"
    >
      <div className="flex min-h-7 flex-wrap items-center gap-x-2 gap-y-1 text-13">
        <span className="font-medium">Query {refName}</span>
        <DatasourceSelect
          compact
          value={query.datasource ?? ""}
          includePanelDefault={panelDatasource}
          variables={datasourceVariables}
          ariaLabel={`Datasource for query ${refName}`}
          disabled={readOnly}
          onChange={(next) => onDatasourceChange(next === "" ? null : next)}
        />
        <span className="ml-auto flex items-center gap-1">
          {marker ? (
            <span className="text-xs text-muted-foreground">{marker}</span>
          ) : null}
          {canRemove ? (
            <Button
              size="icon-xs"
              aria-label={`Remove query ${refName}`}
              onClick={onRemove}
            >
              <XIcon aria-hidden="true" />
            </Button>
          ) : null}
        </span>
      </div>
      {datasources.isPending ? (
        <Skeleton className="h-24 w-full animate-none motion-safe:animate-pulse" />
      ) : (
        <CodeEditor
          value={query.query}
          onChange={onChange}
          datasource={editorDatasource(resolved)}
          readOnly={readOnly}
          ariaLabel={`Query ${refName}`}
          onLint={setLint}
          onFocus={onFocus}
          editorRef={editor}
          autoFocus={autoFocus && !readOnly && !hasCoarsePointer()}
        />
      )}
      <div role="status" className="flex flex-col text-xs">
        <Diagnostics lint={lint} query={query.query} />
      </div>
      {tooLong ? (
        <p className="text-xs text-status-critical">
          The query is longer than {maxQueryLength} characters.
        </p>
      ) : null}
      {keyed(issues, (line) => line).map(({ key, item: line }) => (
        <p key={key} role="alert" className="text-xs text-status-critical">
          {line}
        </p>
      ))}
      {exemplarsOffered && resolved.type === "prometheus" ? (
        <CheckboxField
          label="Exemplars"
          checked={query.exemplar === true}
          disabled={readOnly}
          onChange={onExemplarChange}
        />
      ) : null}
      <div className="mt-1 flex flex-col gap-1.5">
        <Label htmlFor={legendId} className="text-13">
          Legend
        </Label>
        <Input
          id={legendId}
          aria-label={`Legend for query ${refName}`}
          value={query.legend ?? ""}
          maxLength={maxLegendLength}
          readOnly={readOnly}
          className={cn("font-mono", readOnly && "text-muted-foreground")}
          onChange={(event) => onLegendChange(event.target.value)}
        />
      </div>
    </div>
  )
}
