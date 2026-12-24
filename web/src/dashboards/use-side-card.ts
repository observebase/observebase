import { useCallback, useRef } from "react"

import { useActivityStore } from "@/activity/activity-store"
import type { EditGuard } from "@/activity/edit-pane"
import { announcePaneOpening } from "@/components/dock/dock-focus"

import { activityCardId } from "./pane-openers"
import { scrollPaneIntoView } from "./scroll-into-view"
import { useSetDashboardSearch, type DashboardSearch } from "./search"

export function useSideCard(
  search: DashboardSearch,
  { shown, stacked }: { shown: boolean; stacked: boolean }
) {
  const setSearch = useSetDashboardSearch()
  const setOpen = useActivityStore((state) => state.setOpen)
  const editGuard = useRef<EditGuard>(null)

  const closeCard = useCallback(() => {
    setOpen(false)
    if (
      search.panel === undefined &&
      search.edit === undefined &&
      search.share !== true &&
      search.tab === undefined &&
      search.chat === undefined &&
      search.thread === undefined
    ) {
      return
    }
    setSearch((state) => ({
      ...state,
      panel: undefined,
      edit: undefined,
      share: false,
      tab: undefined,
      chat: undefined,
      thread: undefined,
    }))
  }, [
    setOpen,
    setSearch,
    search.panel,
    search.edit,
    search.share,
    search.tab,
    search.chat,
    search.thread,
  ])

  const toggleCard = useCallback(() => {
    if (shown) {
      closeCard()
      return
    }
    announcePaneOpening()
    setOpen(true)
    if (stacked) scrollPaneIntoView(activityCardId)
  }, [shown, closeCard, setOpen, stacked])

  const toggleShare = useCallback(() => {
    const sharing = search.share === true
    const apply = () => {
      if (!sharing) announcePaneOpening()
      setSearch((state) => ({ ...state, edit: undefined, share: !sharing }))
      if (!sharing && stacked) scrollPaneIntoView(activityCardId)
    }
    if (editGuard.current) editGuard.current.leaveThen(apply)
    else apply()
  }, [search.share, setSearch, stacked])

  return { closeCard, toggleCard, toggleShare, editGuard }
}
