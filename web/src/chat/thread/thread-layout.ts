import { create } from "zustand"

const key = "observebase-thread-layout"

export type ThreadLayout = "split" | "same"

function read(): ThreadLayout {
  try {
    return localStorage.getItem(key) === "same" ? "same" : "split"
  } catch {
    return "split"
  }
}

function write(layout: ThreadLayout) {
  try {
    if (layout === "split") localStorage.removeItem(key)
    else localStorage.setItem(key, layout)
  } catch {
    return
  }
}

export const useThreadLayout = create<{
  layout: ThreadLayout
  setLayout: (layout: ThreadLayout) => void
}>((set) => ({
  layout: read(),
  setLayout: (layout) => {
    write(layout)
    set({ layout })
  },
}))
