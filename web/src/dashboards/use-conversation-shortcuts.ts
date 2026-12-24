import { useAgentInfo } from "@/observebase/queries"
import {
  shortcutTarget,
  useDashboardShortcuts,
} from "@/shortcuts/use-dashboard-shortcuts"
import type { Dashboard } from "@/spec"

import { askKeyAction } from "./ask-key"
import { useCanvasTool } from "./canvas-tools"
import { commentKeyAction } from "./comment-key"
import {
  askAboutThisPanel,
  commentOnThisPanel,
  conversationActionsFor,
  focusComment,
} from "./panel-actions"
import { layoutPanelOf } from "./panel-lookup"
import { useSetDashboardSearch } from "./search"

export function useConversationShortcuts({
  spec,
  canComment,
  editing,
  onCanvas,
}: {
  spec: Dashboard
  canComment: boolean
  editing: boolean
  onCanvas: (place: { id: string | undefined; copy: boolean }) => boolean
}) {
  const setSearch = useSetDashboardSearch()
  const tool = useCanvasTool((state) => state.tool)
  const agentAvailable = useAgentInfo().data?.available === true
  const shortcutPlace = () => {
    const target = shortcutTarget()
    const panel = layoutPanelOf(spec, target?.id ?? undefined)
    return {
      panel,
      canvas: onCanvas({ id: panel?.id, copy: target?.copy === true }),
    }
  }
  useDashboardShortcuts({
    comment: () => {
      const { panel, canvas } = shortcutPlace()
      const action = commentKeyAction({
        commenting: tool === "comment",
        panelId: panel?.id,
        canComment,
        editing,
        onCanvas: canvas,
      })
      switch (action.kind) {
        case "leaveMode": {
          useCanvasTool.getState().leave("select")
          return
        }
        case "enterMode": {
          useCanvasTool.getState().leave("comment")
          return
        }
        case "panel":
          commentOnThisPanel(setSearch, action.panelId, canvas)
          return
        case "pane": {
          focusComment(setSearch)
          return
        }
      }
    },
    ask: () => {
      const { panel, canvas } = shortcutPlace()
      const action = askKeyAction({
        asking: tool === "ask",
        panelId: panel?.id,
        panelAskable:
          panel !== undefined &&
          conversationActionsFor(panel, canComment, agentAvailable).ask,
        mayAsk: canComment && agentAvailable,
        editing,
        onCanvas: canvas,
      })
      switch (action.kind) {
        case "leaveMode": {
          useCanvasTool.getState().leave("select")
          return
        }
        case "enterMode": {
          useCanvasTool.getState().leave("ask")
          return
        }
        case "panel":
          askAboutThisPanel(setSearch, action.panelId, canvas)
          return
        case "none":
          return
      }
    },
  })
}
