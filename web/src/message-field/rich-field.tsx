import {
  useImperativeHandle,
  useLayoutEffect,
  useRef,
  type RefObject,
} from "react"
import { history, historyKeymap, standardKeymap } from "@codemirror/commands"
import { Compartment, EditorState, Prec } from "@codemirror/state"
import { EditorView, keymap, placeholder } from "@codemirror/view"

import { cn } from "@/lib/utils"

import {
  indentItem,
  leaveCode,
  linkOver,
  newline,
  outdentItem,
  toggleMark,
} from "./edit-commands"
import type { FieldPlace, MessageFieldProps } from "./field-props"
import { codesOf, liveMarkdown, setMessageMarks } from "./live-markdown"
import type { FieldKeyEvent, TextField } from "./text-field"

const IME_KEY_CODE = 229

const appearance = EditorView.theme({
  "&": { width: "100%", color: "inherit", backgroundColor: "transparent" },
  "&.cm-focused": { outline: "none" },
  ".cm-scroller": {
    fontFamily: "inherit",
    lineHeight: "inherit",
    overflow: "visible",
  },
  ".cm-content": {
    padding: "0",
    minHeight: "inherit",
    caretColor: "var(--foreground)",
  },
  ".cm-line": { padding: "0" },
  ".cm-placeholder": { color: "var(--muted-foreground)" },
})

function keyEvent(event: KeyboardEvent): FieldKeyEvent {
  return {
    key: event.key,
    shiftKey: event.shiftKey,
    altKey: event.altKey,
    ctrlKey: event.ctrlKey,
    metaKey: event.metaKey,
    preventDefault: () => event.preventDefault(),
    stopPropagation: () => event.stopPropagation(),
    nativeEvent: {
      isComposing:
        event.isComposing ||
        // eslint-disable-next-line @typescript-eslint/no-deprecated -- Safari reports the Enter that ends an IME composition only as keyCode 229, with isComposing already false
        event.keyCode === IME_KEY_CODE,
    },
  }
}

function access({ readOnly, disabled }: MessageFieldProps) {
  return [
    EditorState.readOnly.of(readOnly === true || disabled === true),
    EditorView.editable.of(disabled !== true),
  ]
}

function contentAttributes(props: MessageFieldProps) {
  const given: Record<string, string | undefined> = {
    ...props.attributes,
    "aria-label": props.label,
    "aria-invalid": props.invalid === true ? "true" : undefined,
    "aria-disabled": props.disabled === true ? "true" : undefined,
    enterkeyhint: props.enterKeyHint,
  }
  const set = Object.entries(given).filter(
    (entry): entry is [string, string] => entry[1] !== undefined
  )
  return EditorView.contentAttributes.of({
    ...Object.fromEntries(set),
    spellcheck: "true",
    autocorrect: "on",
    autocapitalize: "sentences",
  })
}

function isTextField(element: HTMLElement): element is TextField {
  return "setSelectionRange" in element
}

function asTextField(view: EditorView): TextField | null {
  const at = (offset: number) => Math.min(offset, view.state.doc.length)
  let focusing = false
  function focus(options?: FocusOptions) {
    if (focusing) {
      HTMLElement.prototype.focus.call(view.contentDOM, options)
      return
    }
    focusing = true
    view.focus()
    focusing = false
  }
  const element: HTMLElement = Object.defineProperties(view.contentDOM, {
    value: { get: () => view.state.doc.toString() },
    selectionStart: { get: () => view.state.selection.main.from },
    selectionEnd: { get: () => view.state.selection.main.to },
    disabled: { get: () => !view.state.facet(EditorView.editable) },
    form: { get: () => view.dom.closest("form") },
    focus: { value: focus },
    setSelectionRange: {
      value: (start: number, end: number) =>
        view.dispatch({
          selection: { anchor: at(start), head: at(end) },
          scrollIntoView: true,
        }),
    },
  })
  return isTextField(element) ? element : null
}

function changeBetween(before: string, after: string) {
  const limit = Math.min(before.length, after.length)
  let head = 0
  while (head < limit && before[head] === after[head]) head += 1
  let tail = 0
  while (
    tail < limit - head &&
    before[before.length - 1 - tail] === after[after.length - 1 - tail]
  ) {
    tail += 1
  }
  return {
    from: head,
    to: before.length - tail,
    insert: after.slice(head, after.length - tail),
  }
}

export function RichField(
  props: MessageFieldProps & { place: RefObject<FieldPlace | null> }
) {
  const { field, value, marks, textClassName, heightClassName, fill } = props
  const host = useRef<HTMLDivElement>(null)
  const viewRef = useRef<EditorView | null>(null)
  const accessPart = useRef(new Compartment())
  const attributesPart = useRef(new Compartment())
  const placeholderPart = useRef(new Compartment())
  const latest = useRef(props)
  useLayoutEffect(() => {
    latest.current = props
  })

  useLayoutEffect(() => {
    const place = latest.current.place.current
    const doc = latest.current.value
    const view = new EditorView({
      ...(host.current === null ? {} : { parent: host.current }),
      state: EditorState.create({
        doc,
        ...(place === null
          ? {}
          : {
              selection: {
                anchor: Math.min(place.start, doc.length),
                head: Math.min(place.end, doc.length),
              },
            }),
        extensions: [
          Prec.highest(
            EditorView.domEventHandlers({
              keydown: (event) => {
                latest.current.onKeyDown?.(keyEvent(event))
                return event.defaultPrevented
              },
              paste: (event, view) =>
                linkOver(
                  view,
                  event.clipboardData?.getData("text/plain") ?? "",
                  codesOf(view.state)
                ),
              click: (_, view) => {
                latest.current.onClick?.(view.state.selection.main.from)
              },
              blur: () => {
                latest.current.onBlur?.()
              },
            })
          ),
          keymap.of([
            { key: "Enter", run: newline(codesOf), shift: newline(codesOf) },
            { key: "ArrowDown", run: leaveCode(codesOf) },
            { key: "Tab", run: indentItem, shift: outdentItem },
            { key: "Mod-b", run: toggleMark("**") },
            { key: "Mod-i", run: toggleMark("*") },
            { key: "Mod-e", run: toggleMark("`") },
            { key: "Mod-Shift-x", run: toggleMark("~~") },
            ...historyKeymap,
            ...standardKeymap,
          ]),
          history(),
          EditorView.lineWrapping,
          appearance,
          liveMarkdown,
          accessPart.current.of(access(latest.current)),
          attributesPart.current.of(contentAttributes(latest.current)),
          placeholderPart.current.of(
            placeholder(latest.current.placeholder ?? "")
          ),
          EditorView.updateListener.of((update) => {
            const caret = update.state.selection.main.to
            if (update.docChanged) {
              const text = update.state.doc.toString()
              if (text !== latest.current.value) {
                latest.current.onChange(text, caret)
              }
            }
            if (update.docChanged || update.selectionSet) {
              if (update.view.hasFocus) latest.current.onCaret?.(caret)
            }
          }),
        ],
      }),
    })
    viewRef.current = view
    if (place !== null) view.focus()
    return () => {
      view.destroy()
      viewRef.current = null
    }
  }, [])

  useImperativeHandle<TextField | null, TextField | null>(
    field,
    () => (viewRef.current === null ? null : asTextField(viewRef.current)),
    []
  )

  useLayoutEffect(() => {
    const view = viewRef.current
    if (view === null) return
    const current = view.state.doc.toString()
    const next = value.replace(/\r\n?/g, "\n")
    if (current !== next) {
      const changes = changeBetween(current, next)
      const { length } = view.state.changes(changes).apply(view.state.doc)
      view.dispatch({ changes, selection: { anchor: length } })
    }
  }, [value])

  useLayoutEffect(() => {
    viewRef.current?.dispatch({ effects: setMessageMarks.of(marks ?? []) })
  }, [marks])

  const attributeKey = JSON.stringify([
    props.label,
    props.invalid,
    props.disabled,
    props.readOnly,
    props.enterKeyHint,
    props.placeholder,
    props.attributes,
  ])
  useLayoutEffect(() => {
    viewRef.current?.dispatch({
      effects: [
        accessPart.current.reconfigure(access(latest.current)),
        attributesPart.current.reconfigure(contentAttributes(latest.current)),
        placeholderPart.current.reconfigure(
          placeholder(latest.current.placeholder ?? "")
        ),
      ],
    })
  }, [attributeKey])

  return (
    <div
      data-message-field=""
      className={cn(
        "relative w-full min-w-0 cursor-text overflow-y-auto wrap-anywhere",
        textClassName,
        heightClassName,
        props.disabled === true && "cursor-not-allowed opacity-60",
        fill === true && "h-full max-h-none"
      )}
      onMouseDown={(event) => {
        if (
          event.target !== event.currentTarget &&
          event.target !== host.current
        )
          return
        event.preventDefault()
        viewRef.current?.focus()
      }}
    >
      <div ref={host} style={{ minHeight: `${props.rows ?? 1}lh` }} />
    </div>
  )
}
