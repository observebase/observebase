import { create } from "zustand"

export const useShownObservation = create<{
  agentId: string | null
  show: (agentId: string) => void
  hide: () => void
}>((set) => ({
  agentId: null,
  show: (agentId) => set({ agentId }),
  hide: () => set({ agentId: null }),
}))
