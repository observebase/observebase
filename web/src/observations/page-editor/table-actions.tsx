import type { Editor } from "@tiptap/core"
import type { EditorState } from "@tiptap/pm/state"
import { isInTable, selectedRect } from "@tiptap/pm/tables"
import { Columns3Icon, Rows3Icon, Trash2Icon } from "lucide-react"

import type { MenuItem } from "@/dashboards/panel-menu"

import { rowIdOf } from "./page-rows"
import { useEditorValue } from "./use-editor-value"

type TableEdit = "addRow" | "addColumn" | "deleteRow" | "deleteColumn"

const edits: readonly TableEdit[] = [
  "addRow",
  "addColumn",
  "deleteRow",
  "deleteColumn",
]

export function tableEditsAt(state: EditorState, rowId: string): TableEdit[] {
  const { $head } = state.selection
  if ($head.depth === 0 || rowIdOf($head.node(1)) !== rowId) return []
  if (!isInTable(state)) return []
  const { top, left, right, map } = selectedRect(state)
  const holdsHeader = top === 0
  const holdsEveryColumn = left === 0 && right === map.width
  return edits.filter(
    (edit) =>
      !(edit === "deleteRow" && holdsHeader) &&
      !(edit === "deleteColumn" && holdsEveryColumn)
  )
}

export function editTable(editor: Editor, edit: TableEdit): void {
  const chain = editor.chain().focus()
  switch (edit) {
    case "addRow":
      chain.addRowAfter().run()
      return
    case "addColumn":
      chain.addColumnAfter().run()
      return
    case "deleteRow":
      chain.deleteRow().run()
      return
    case "deleteColumn":
      chain.deleteColumn().run()
  }
}

const labels: Record<TableEdit, string> = {
  addRow: "Add a row",
  addColumn: "Add a column",
  deleteRow: "Delete this row",
  deleteColumn: "Delete this column",
}

const icons = {
  addRow: <Rows3Icon aria-hidden="true" />,
  addColumn: <Columns3Icon aria-hidden="true" />,
  deleteRow: <Trash2Icon aria-hidden="true" />,
  deleteColumn: <Trash2Icon aria-hidden="true" />,
}

export function useTableActions(editor: Editor, rowId: string): MenuItem[] {
  const offered = useEditorValue(editor, (state) =>
    tableEditsAt(state, rowId).join(" ")
  )
  const offeredEdits = new Set(offered.split(" "))
  return edits
    .filter((edit) => offeredEdits.has(edit))
    .map((edit) => ({
      id: edit,
      label: labels[edit],
      icon: icons[edit],
      onSelect: () => editTable(editor, edit),
    }))
}
