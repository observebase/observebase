import { create } from "zustand"

type MarginState = {
  active: string | null
  takesFocus: boolean
  show: (key: string | null, options?: { focus: boolean }) => void
  focused: () => void
}

export const useMarginStore = create<MarginState>()((set) => ({
  active: null,
  takesFocus: false,
  show: (active, { focus } = { focus: false }) =>
    set({ active, takesFocus: focus && active !== null }),
  focused: () => set({ takesFocus: false }),
}))
