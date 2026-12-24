import { useMemo } from "react"

import { useOpenChat } from "@/comments/ask-popover"
import { useCanvasGate, useShowPostedComment } from "@/comments/canvas-composer"
import type { CanvasHost } from "@/comments/canvas-host"

import type { SidePanelCard } from "./dock"

export function useDashboardCanvasHost(
  dashboardId: string,
  pane: SidePanelCard | null,
  canComment: boolean,
  layoutEditing: boolean
): CanvasHost {
  const gate = useCanvasGate(canComment, layoutEditing)
  const { chatId, select } = useOpenChat(dashboardId, pane)
  const showPosted = useShowPostedComment(pane)
  return useMemo(
    () => ({
      subject: { kind: "dashboard", id: dashboardId },
      gate,
      chat: { chatId, select },
      showPosted,
    }),
    [dashboardId, gate, chatId, select, showPosted]
  )
}
