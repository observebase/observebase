import { useCallback, useId, useState, type KeyboardEvent } from "react"
import type { Editor } from "@tiptap/core"
import { EditorState, TextSelection } from "@tiptap/pm/state"

import { AnswerMarkdown } from "@/answers/answer-markdown"
import { Button } from "@/components/ui/button"
import { isModEnter } from "@/lib/shortcuts"

import { blockTitle } from "../block-rows"
import { markdownIn } from "../block-text"
import { positionAfterLetters } from "../click-letters"
import { BlockVersionConflict, blockWriteProblem } from "../errors"
import { suggestionKey } from "../margin/margin-notes"
import { useMarginStore } from "../margin/margin-store"
import type { Block } from "../queries"
import { sectionId } from "../section-id"
import { useSuggestChange } from "../suggestion-queries"
import { changeDraftKey, usePersonId, useUnsent } from "../unsent-text"
import { createPageEditor } from "./create-editor"
import { isBlank, isTextRow, PageText } from "./page-rows"
import { ObjectRow, RawMarkdown, TextRow } from "./page-schema"
import { textClass } from "./text-class"

const rows = [
  TextRow,
  ObjectRow,
  RawMarkdown.extend({
    renderHTML: ({ node }) => [
      "pre",
      { "data-raw-markdown": "" },
      String(node.attrs.source),
    ],
  }),
]

const askNothing = { isNeeded: () => false, ask: () => undefined }

function openDraft(
  host: HTMLElement,
  block: Block,
  key: string,
  label: string,
  hintId: string
): { editor: Editor; read: () => string } {
  const editor = createPageEditor({
    rows,
    question: askNothing,
    attributes: {
      role: "textbox",
      "aria-multiline": "true",
      "aria-label": label,
      "aria-describedby": hintId,
      class: `${textClass} outline-none`,
    },
  })
  const text = new PageText(editor.schema)
  const draft = useUnsent.getState().drafts[key]
  const row = text.rowFor(
    {
      ...block,
      body: { markdown: draft?.text ?? markdownIn(block.body) },
      allowed_actions: ["update"],
      run_id: null,
    },
    block.id
  )
  editor.view.updateState(
    EditorState.create({
      doc: editor.schema.node("doc", null, [row]),
      plugins: editor.state.plugins,
    })
  )
  host.append(editor.view.dom)
  return {
    editor,
    read: () =>
      editor.state.doc.children
        .filter((each) => isTextRow(each) && !isBlank(each))
        .map((each) => text.markdownOf(each))
        .join("\n\n"),
  }
}

export default function SuggestionDraft({ block }: { block: Block }) {
  const key = changeDraftKey(usePersonId(), block.id)
  const draft = useUnsent((state) => state.drafts[key])
  const suggest = useSuggestChange(block.observation_id)
  const [opened] = useState(block)
  const hintId = useId()
  const title = blockTitle(block)

  const mount = useCallback(
    (host: HTMLDivElement | null) => {
      if (host === null) return
      const { editor, read } = openDraft(
        host,
        opened,
        key,
        `Your change to ${blockTitle(opened)}`,
        hintId
      )
      editor.on("transaction", ({ transaction }) => {
        if (!transaction.docChanged) return
        const { drafts, write } = useUnsent.getState()
        const current = drafts[key]
        if (current !== undefined) write(key, { ...current, text: read() })
      })
      const { opened: wanted, focused } = useUnsent.getState()
      if (wanted?.key === key) {
        focused()
        const { doc, tr } = editor.state
        const caret =
          wanted.lettersBefore === null
            ? TextSelection.atEnd(doc)
            : TextSelection.near(
                doc.resolve(positionAfterLetters(doc, wanted.lettersBefore)),
                -1
              )
        editor.view.dispatch(tr.setSelection(caret))
        editor.view.focus()
      }
      return () => editor.destroy()
    },
    [opened, key, hintId]
  )

  if (draft === undefined) return null
  const { text, version } = draft
  const now = markdownIn(block.body)
  const conflict = version !== block.version
  const isSame = text.trim() === now.trim()
  const problem =
    suggest.error === null || suggest.error instanceof BlockVersionConflict
      ? null
      : blockWriteProblem(suggest.error).text

  function close() {
    useUnsent.getState().write(key, null)
    requestAnimationFrame(() =>
      document.getElementById(sectionId(block.id))?.focus()
    )
  }

  function send() {
    if (isSame || suggest.isPending) return
    suggest.mutate(
      {
        blockId: block.id,
        version: block.version,
        action: "replace",
        body: { markdown: text },
      },
      {
        onSuccess: (suggestion) => {
          close()
          useMarginStore.getState().show(suggestionKey(suggestion.id))
        },
      }
    )
  }

  function onKeyDown(event: KeyboardEvent) {
    if (!isModEnter(event)) return
    event.preventDefault()
    event.stopPropagation()
    send()
  }

  return (
    <div
      className="flex flex-col gap-3 rounded-card border border-dashed border-primary p-3"
      onKeyDown={onKeyDown}
    >
      <p id={hintId} className="text-xs text-muted-foreground">
        Change the text here. The page stays as it is until an editor accepts.
      </p>
      <div ref={mount} />
      {conflict ? (
        <div
          role="alert"
          className="flex flex-col gap-2 rounded-control border p-2 text-13"
        >
          <p>
            {title} changed after you started. This is its text now. Your change
            would replace it.
          </p>
          <AnswerMarkdown markdown={now} agent={block.agent_text} />
        </div>
      ) : null}
      {problem === null ? null : (
        <p role="alert" className="text-13 text-destructive">
          {problem}
        </p>
      )}
      <div className="flex items-center gap-2">
        <Button
          size="sm"
          focusableWhenDisabled
          disabled={isSame || suggest.isPending}
          aria-busy={suggest.isPending}
          onClick={send}
        >
          {conflict ? "Suggest mine anyway" : "Suggest"}
        </Button>
        <Button variant="ghost" size="sm" onClick={close}>
          Cancel
        </Button>
      </div>
    </div>
  )
}
