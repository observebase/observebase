import { Editor, Extension, type Extensions } from "@tiptap/core"
import type { Node } from "@tiptap/pm/model"
import type { Transaction } from "@tiptap/pm/state"

import {
  backspaceAtRowStart,
  deleteAtRowEnd,
  enterInRow,
  wellFormedRows,
} from "./page-commands"
import { askBeforeRemoval, keepLoneRowsApart } from "./page-guards"
import { ObjectRow, PageDocument, RawMarkdown, TextRow } from "./page-schema"
import { textExtensions } from "./text-extensions"

export type RemovalQuestion = {
  isNeeded: (row: Node) => boolean
  ask: (rows: Node[], tr: Transaction) => void
}

const aboveListKeys = 1000

function pageBehaviour(question: RemovalQuestion) {
  return Extension.create({
    name: "pageBehaviour",
    priority: aboveListKeys,
    addKeyboardShortcuts() {
      const run = (command: typeof enterInRow) => (): boolean => {
        const { state, view } = this.editor
        return command(state, (tr) => view.dispatch(tr))
      }
      return {
        Enter: run(enterInRow),
        Backspace: run(backspaceAtRowStart),
        Delete: run(deleteAtRowEnd),
      }
    },
    addProseMirrorPlugins: () => [
      keepLoneRowsApart(),
      wellFormedRows(),
      askBeforeRemoval(question.isNeeded, question.ask),
    ],
  })
}

const clearOfPageBars = { top: 56, right: 0, bottom: 96, left: 0 }

const plainRows: Extensions = [TextRow, ObjectRow, RawMarkdown]

export function createPageEditor({
  rows = plainRows,
  question,
  more = [],
  attributes = {},
}: {
  rows?: Extensions
  question: RemovalQuestion
  more?: Extensions
  attributes?: Record<string, string>
}): Editor {
  return new Editor({
    extensions: [
      PageDocument,
      ...rows,
      ...textExtensions,
      pageBehaviour(question),
      ...more,
    ],
    editorProps: {
      attributes,
      scrollThreshold: clearOfPageBars,
      scrollMargin: clearOfPageBars,
    },
  })
}
