import { create } from "zustand"

type Picked = { runId: string; evidenceId: string | null }

export const railTabs = ["evidence", "ledger", "diff", "pinned"] as const

type RailTab = (typeof railTabs)[number]

type RailState = {
  closed: boolean
  summoned: boolean
  picked: Picked | null
  holds: number
  tab: RailTab | null
  setClosed: (closed: boolean) => void
  pick: (runId: string, evidenceId: string | null) => void
  setTab: (tab: RailTab) => void
  openTab: (tab: RailTab, runId?: string) => void
  show: (runId: string, evidenceId: string) => void
  dismiss: () => void
  hold: () => void
  release: () => void
}

export const useRailStore = create<RailState>((set) => ({
  closed: false,
  summoned: false,
  picked: null,
  holds: 0,
  tab: null,
  setClosed: (closed) => set(closed ? { closed, summoned: false } : { closed }),
  pick: (runId, evidenceId) =>
    set(
      evidenceId === null
        ? { picked: { runId, evidenceId } }
        : { picked: { runId, evidenceId }, tab: "evidence" }
    ),
  setTab: (tab) => set({ tab }),
  openTab: (tab, runId) =>
    set(
      runId === undefined
        ? { tab, closed: false, summoned: true }
        : {
            tab,
            closed: false,
            summoned: true,
            picked: { runId, evidenceId: null },
          }
    ),
  show: (runId, evidenceId) =>
    set({
      picked: { runId, evidenceId },
      tab: "evidence",
      closed: false,
      summoned: true,
    }),
  dismiss: () => set({ summoned: false }),
  hold: () => set((state) => ({ holds: state.holds + 1 })),
  release: () => set((state) => ({ holds: Math.max(0, state.holds - 1) })),
}))
