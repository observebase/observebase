import { useState } from "react"

import { useActivityStore } from "@/activity/activity-store"

import { arrangingPaneAfter, type ArrangingPane } from "./dock"
import type { DashboardSearch } from "./search"

export function usePaneAside(
  search: DashboardSearch,
  { arranging, setsAside }: { arranging: boolean; setsAside: boolean }
): boolean {
  const openings = useActivityStore((state) => state.openings)
  const [seenOpenings, setSeenOpenings] = useState(openings)
  const address = [search.tab, search.chat, search.thread].join("|")
  const [seenAddress, setSeenAddress] = useState(address)
  const [pane, setPane] = useState<ArrangingPane>(null)
  const nextPane = arrangingPaneAfter(pane, {
    arranging,
    setsAside,
    reopened: seenOpenings !== openings || seenAddress !== address,
  })
  if (seenOpenings !== openings) setSeenOpenings(openings)
  if (seenAddress !== address) setSeenAddress(address)
  if (nextPane !== pane) setPane(nextPane)
  return nextPane === "aside"
}
