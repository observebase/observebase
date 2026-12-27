import { useCallback, useSyncExternalStore } from "react"
import type { Editor } from "@tiptap/core"
import type { EditorState } from "@tiptap/pm/state"

export function useEditorValue<T>(
  editor: Editor,
  read: (state: EditorState) => T
): T {
  const subscribe = useCallback(
    (changed: () => void) => {
      editor.on("transaction", changed)
      return () => {
        editor.off("transaction", changed)
      }
    },
    [editor]
  )
  return useSyncExternalStore(subscribe, () => read(editor.state))
}
