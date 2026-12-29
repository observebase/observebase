import { useEffect, useState } from "react"

import { useInputMode } from "@/ask/input-mode"
import { useAgentInfo } from "@/observebase/queries"

import { useLeaveAskOnSavedOpen } from "@/saved-searches/saved-open"

import { defaultLanguage, editableQuery } from "./query-form"
import { editorPatch, isSearchFamily, openingEditor } from "./search"
import { canBuild } from "./builder"
import type { LogsWorkspace } from "./workspace"

export function useEditorMode({
  datasource,
  search,
  update,
}: Pick<LogsWorkspace, "datasource" | "search" | "update">): Pick<
  LogsWorkspace,
  "mode" | "setMode" | "labels"
> {
  const { type } = datasource
  const language = defaultLanguage(datasource)
  const agentAvailable = useAgentInfo().data?.available === true
  const [mode, setInputMode] = useInputMode({
    agentAvailable,
    builderCanShow:
      search.editor === "builder" &&
      isSearchFamily(type) &&
      canBuild(editableQuery(search.q ?? "", language)),
    ...openingEditor(search),
  })
  const [labelsOpen, setLabelsOpen] = useState(search.editor === "builder")
  const [editorChosen, setEditorChosen] = useState(false)
  const setMode: typeof setInputMode = (next, remember) => {
    setEditorChosen(true)
    setInputMode(next, remember)
  }
  useLeaveAskOnSavedOpen(mode, setMode)
  const shownEditor =
    type === "loki" && mode !== "ask" ? (labelsOpen ? "builder" : "code") : mode
  useEffect(() => {
    const patch = editorChosen ? editorPatch(search, shownEditor) : null
    if (patch !== null) update(patch, { replace: true })
  }, [editorChosen, search, shownEditor, update])

  return {
    mode,
    setMode,
    labels: {
      open: labelsOpen,
      setOpen: (open) => {
        setEditorChosen(true)
        setLabelsOpen(open)
      },
    },
  }
}
