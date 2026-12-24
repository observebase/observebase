import { useEffect } from "react"
import { useQueryClient } from "@tanstack/react-query"
import { useNavigate } from "@tanstack/react-router"

import { refreshChat } from "@/chat/chats-queries"
import { refreshDashboard } from "@/dashboards/queries"
import { dashboardLink, runLink } from "@/lib/links"

import type { RunPage, RunPageMove } from "./run-page"

function pageId(page: RunPage): string {
  return page.kind === "dashboard" ? page.dashboardId : page.requestId
}

export function useRunPageMove(decision: RunPageMove) {
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const page = decision.move === "stay" ? null : decision.to
  const kind = page?.kind
  const id = page === null ? undefined : pageId(page)
  const chatId = page?.kind === "dashboard" ? page.chatId : undefined
  useEffect(() => {
    if (kind === undefined || id === undefined) return
    if (kind !== "dashboard") {
      void navigate({
        ...(kind === "chat"
          ? runLink(id)
          : { to: "/b/$requestId", params: { requestId: id } }),
        replace: true,
      })
      return
    }
    if (chatId === undefined) return
    let current = true
    void Promise.allSettled([
      refreshChat(queryClient, chatId),
      refreshDashboard(queryClient, id),
    ]).then(() => {
      if (!current) return
      void navigate({
        ...dashboardLink(id),
        search: { tab: "chat", chat: chatId },
        replace: true,
        viewTransition: true,
      })
    })
    return () => {
      current = false
    }
  }, [kind, id, chatId, navigate, queryClient])
}
