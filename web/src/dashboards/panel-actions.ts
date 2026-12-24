import { useActivityStore } from "@/activity/activity-store"
import { useAgentInfo } from "@/observebase/queries"
import { isDataPanel, type LayoutPanel } from "@/spec"

import { openKeyDraft } from "./canvas-tools"

import type { DashboardSearch, useSetDashboardSearch } from "./search"

type SetSearch = ReturnType<typeof useSetDashboardSearch>

function onDiscussionTab(state: DashboardSearch): DashboardSearch {
  return state.tab === "discussion" ? state : { ...state, tab: "discussion" }
}

export type ConversationActions = { comment: boolean; ask: boolean }

export function conversationActionsFor(
  panel: LayoutPanel,
  canComment: boolean,
  agentAvailable: boolean
): ConversationActions {
  return {
    comment: canComment,
    ask: canComment && isDataPanel(panel) && agentAvailable,
  }
}

export function useConversationActions(
  panel: LayoutPanel,
  canComment: boolean
): ConversationActions {
  const agentAvailable = useAgentInfo().data?.available === true
  return conversationActionsFor(panel, canComment, agentAvailable)
}

export function focusComment(setSearch: SetSearch) {
  const store = useActivityStore.getState()
  store.setOpen(true)
  setSearch(onDiscussionTab)
  store.requestComposerFocus()
}

function commentOnPanel(setSearch: SetSearch, panelId: string) {
  useActivityStore.getState().setOpen(true)
  setSearch((state) => ({
    ...onDiscussionTab(state),
    panel: panelId,
    edit: undefined,
  }))
}

export type CommentPlace = "canvas" | "pane"

export function commentOnThisPanel(
  setSearch: SetSearch,
  panelId: string,
  onCanvas: boolean
): CommentPlace {
  if (onCanvas) {
    openKeyDraft(panelId, "comment")
    return "canvas"
  }
  commentOnPanel(setSearch, panelId)
  useActivityStore.getState().requestComposerFocus()
  return "pane"
}

export function askAboutThisPanel(
  setSearch: SetSearch,
  panelId: string,
  onCanvas: boolean
): CommentPlace {
  if (onCanvas) {
    openKeyDraft(panelId, "ask")
    return "canvas"
  }
  useActivityStore.getState().setOpen(true)
  setSearch((state) => ({
    ...state,
    tab: "chat",
    panel: panelId,
    edit: undefined,
  }))
  return "pane"
}

export function editPanelQuery(setSearch: SetSearch, panelId: string) {
  useActivityStore.getState().setOpen(true)
  setSearch((state) => ({ ...state, panel: panelId, edit: "query" }))
}
