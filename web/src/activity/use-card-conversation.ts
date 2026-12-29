import { useCallback, useEffect, useRef } from "react"

import { useThreadHome } from "@/chat/thread/open-thread"
import { threadLineOf } from "@/chat/thread/thread-line-element"
import {
  useThreadListEndsWith,
  useThreadListOf,
} from "@/chat/thread/thread-list-store"
import { useThreadPlacement } from "@/chat/thread/thread-placement"
import { openThreadCount, useThreads } from "@/comments/thread-queries"
import { rightPanelMin } from "@/components/dock/panel-width"
import type { SidePanelCard } from "@/dashboards/dock"
import {
  useDashboardSearch,
  useSetDashboardSearch,
  type SidePanelTab,
} from "@/dashboards/search"
import { useFeedKeeper } from "@/lib/feed-place"
import { withoutKeys } from "@/lib/without-keys"

import { useCurrentChat } from "./activity-store"
import { useDashboardThread } from "./dashboard-thread"

const dashboardThreads = { kind: "dashboard" } as const
const besideConversation = {
  otherPanels: [rightPanelMin],
  sidebarCollapsed: true,
}

export type CardConversation = ReturnType<typeof useCardConversation>

export function useCardConversation(
  dashboardId: string,
  view: SidePanelCard,
  hidden: boolean
) {
  const search = useDashboardSearch()
  const setSearch = useSetDashboardSearch()
  const chatId = useCurrentChat(dashboardId, search.chat)
  const conversing = view === "chat" || view === "discussion"
  const tab: SidePanelTab = conversing ? view : "activity"
  const threadId = conversing && !hidden ? search.open : undefined
  const thread = useDashboardThread(
    threadId,
    view === "chat" ? chatId : undefined
  )
  const placement = useThreadPlacement(besideConversation)
  const beside = placement.at === "beside"
  const home = useThreadHome()
  const feedPlace = useFeedKeeper(`${tab}|${chatId}`)
  useThreadListEndsWith(`${dashboardId}|${tab}|${chatId}`)
  const listShown =
    useThreadListOf(chatId) &&
    !hidden &&
    view === "chat" &&
    threadId === undefined
  const openThreads = openThreadCount(
    useThreads(`dashboard:${dashboardId}`).threads
  )
  const closeThread = useCallback(
    () => setSearch((state) => withoutKeys(state, ["open"])),
    [setSearch]
  )
  return {
    chatId,
    tab,
    threadId,
    thread,
    threadInCard: beside && !thread.missing ? undefined : threadId,
    placement,
    home,
    feedPlace,
    listInCard: listShown && !beside,
    listBeside: listShown && beside,
    listSource:
      chatId === undefined
        ? null
        : ({ kind: "chat", chatId, opensIn: dashboardThreads } as const),
    openThreads,
    closeThread,
    back: {
      label: tab === "chat" ? "Back to chat" : "Back to discussion",
      onBack: closeThread,
    },
  }
}

export function useReturnToThreadLine(
  threadInCard: string | undefined,
  threadId: string | undefined
) {
  const leftThread = useRef<string | undefined>(undefined)
  useEffect(() => {
    if (threadInCard !== undefined) {
      leftThread.current = threadInCard
      return
    }
    const left = leftThread.current
    leftThread.current = undefined
    if (left !== undefined && threadId === undefined) {
      threadLineOf(left)?.focus()
    }
  }, [threadInCard, threadId])
}
