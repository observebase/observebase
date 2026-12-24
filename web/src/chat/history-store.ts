import { create } from "zustand"

export const historyTabs = ["chats", "imports"] as const

type HistoryTab = (typeof historyTabs)[number]

type HistoryPanelState = {
  open: boolean
  tab: HistoryTab
  setOpen: (open: boolean) => void
  setTab: (tab: HistoryTab) => void
}

export const useHistoryPanel = create<HistoryPanelState>()((set) => ({
  open: false,
  tab: "chats",
  setOpen: (open) => set({ open }),
  setTab: (tab) => set({ tab }),
}))
