import {
  useEffect,
  useImperativeHandle,
  useRef,
  useState,
  type Ref,
} from "react"
import { closeCompletion, completionStatus } from "@codemirror/autocomplete"
import { Compartment, EditorState, Prec } from "@codemirror/state"
import { EditorView } from "@codemirror/view"

import { cn } from "@/lib/utils"

import { languageFor, nameCompletions } from "./extensions"
import type { EditPlan, TextEdit } from "./edit-plan"
import { lintLines } from "./lint-lines"
import { serverLinter, type LintResult } from "./server-lint"
import "./query-editor.css"

export type CodeEditorHandle = {
  focusAt: (from: number) => void
  closeCompletions: () => void
  editAtCursor: (plan: EditPlan) => void
}

type Props = {
  value: string
  onChange: (value: string) => void
  datasource: { type?: string; uid?: string }
  readOnly: boolean
  ariaLabel: string
  onLint?: (result: LintResult) => void
  editorRef?: Ref<CodeEditorHandle>
  autoFocus?: boolean
  onFocus?: () => void
  completionNames?: readonly string[]
  onSubmit?: () => void
}

const appearance = Prec.highest(
  EditorView.theme({
    "&": { fontSize: "12.5px" },
    ".cm-scroller": { lineHeight: "1.6" },
    ".cm-gutters": {
      backgroundColor: "transparent",
      borderRight: "1px solid var(--border)",
    },
    ".cm-activeLine, .cm-activeLineGutter": { backgroundColor: "transparent" },
  })
)

const IME_KEY_CODE = 229

function isPlainEnter(event: KeyboardEvent) {
  return (
    event.key === "Enter" &&
    // eslint-disable-next-line @typescript-eslint/no-deprecated -- Safari reports the Enter that ends an IME composition only as keyCode 229, with isComposing already false
    event.keyCode !== IME_KEY_CODE &&
    !event.shiftKey &&
    !event.ctrlKey &&
    !event.metaKey &&
    !event.altKey
  )
}

function accessMode(readOnly: boolean) {
  return [EditorState.readOnly.of(readOnly), EditorView.editable.of(!readOnly)]
}

function labelAttributes(ariaLabel: string) {
  return EditorView.contentAttributes.of({ "aria-label": ariaLabel })
}

export function CodeEditor({
  value,
  onChange,
  datasource,
  readOnly,
  ariaLabel,
  onLint,
  editorRef,
  autoFocus = false,
  onFocus,
  completionNames,
  onSubmit,
}: Props) {
  const host = useRef<HTMLDivElement>(null)
  const viewRef = useRef<EditorView | null>(null)
  const [access] = useState(() => new Compartment())
  const [label] = useState(() => new Compartment())
  const [names] = useState(() => new Compartment())
  const initialNames = useRef(completionNames)
  const refocus = useRef(autoFocus)
  const latest = useRef({
    value,
    onChange,
    onLint,
    readOnly,
    ariaLabel,
    onFocus,
    onSubmit,
  })
  useEffect(() => {
    latest.current = {
      value,
      onChange,
      onLint,
      readOnly,
      ariaLabel,
      onFocus,
      onSubmit,
    }
  })

  useEffect(() => {
    const current = latest.current
    const view = new EditorView({
      ...(host.current === null ? {} : { parent: host.current }),
      state: EditorState.create({
        doc: current.value,
        extensions: [
          languageFor(datasource.type),
          datasource.uid === undefined
            ? []
            : [
                serverLinter(datasource.uid, (result) =>
                  latest.current.onLint?.(result)
                ),
                lintLines(),
              ],
          Prec.high(
            EditorView.domEventHandlers({
              keydown: (event, view) => {
                const submit = latest.current.onSubmit
                if (submit === undefined || !isPlainEnter(event)) return false
                if (view.composing || event.isComposing) return false
                event.preventDefault()
                submit()
                return true
              },
            })
          ),
          appearance,
          access.of(accessMode(current.readOnly)),
          label.of(labelAttributes(current.ariaLabel)),
          names.of(nameCompletions(initialNames.current ?? [])),
          EditorView.domEventHandlers({
            focus: () => {
              latest.current.onFocus?.()
            },
          }),
          EditorView.updateListener.of((update) => {
            if (!update.view.hasFocus && completionStatus(update.state)) {
              queueMicrotask(() => {
                if (viewRef.current === update.view)
                  closeCompletion(update.view)
              })
            }
            if (update.docChanged) {
              latest.current.onChange(update.state.doc.toString())
            }
          }),
        ],
      }),
    })
    viewRef.current = view
    if (refocus.current) view.focus()
    return () => {
      refocus.current = view.dom.contains(document.activeElement)
      view.destroy()
      viewRef.current = null
    }
  }, [datasource.type, datasource.uid, access, label, names])

  useEffect(() => {
    viewRef.current?.dispatch({
      effects: access.reconfigure(accessMode(readOnly)),
    })
  }, [readOnly, access])

  useEffect(() => {
    viewRef.current?.dispatch({
      effects: label.reconfigure(labelAttributes(ariaLabel)),
    })
  }, [ariaLabel, label])

  useEffect(() => {
    initialNames.current = completionNames
    viewRef.current?.dispatch({
      effects: names.reconfigure(nameCompletions(completionNames ?? [])),
    })
  }, [completionNames, names])

  useEffect(() => {
    const view = viewRef.current
    if (!view || view.state.doc.toString() === value) return
    view.dispatch({
      changes: { from: 0, to: view.state.doc.length, insert: value },
    })
  }, [value])

  function applyEdit(edit: TextEdit) {
    const view = viewRef.current
    if (!view) return
    view.dispatch({
      changes: edit,
      selection: { anchor: edit.from + edit.insert.length },
      scrollIntoView: true,
    })
    view.focus()
  }

  useImperativeHandle(editorRef, () => ({
    closeCompletions() {
      const view = viewRef.current
      if (view) closeCompletion(view)
    },
    focusAt(from) {
      const view = viewRef.current
      if (!view) return
      const anchor = Math.min(Math.max(from, 0), view.state.doc.length)
      view.dispatch({ selection: { anchor }, scrollIntoView: true })
      view.focus()
    },
    editAtCursor(plan) {
      const view = viewRef.current
      if (!view) return
      const range = view.state.selection.main
      applyEdit(plan(view.state.doc.toString(), range.from, range.to))
    },
  }))

  return (
    <div
      ref={host}
      className={cn(
        "overflow-hidden rounded-control border border-input bg-transparent focus-within:border-ring focus-within:ring-2 focus-within:ring-ring [&_.cm-content]:min-h-14! [&_.cm-editor]:max-h-[50vh]",
        readOnly && "border-transparent bg-muted/50 dark:bg-muted/30"
      )}
    />
  )
}
