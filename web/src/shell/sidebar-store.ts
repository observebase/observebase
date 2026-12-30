import { create } from "zustand"
import * as z from "zod/mini"

import { parseJson } from "@/lib/parse"

import {
  clampSidebarWidth,
  parseStoredWidth,
  sidebarDefaultWidth,
} from "./sidebar-width"

const widthKey = "observebase-sidebar-width"
const collapsedKey = "observebase-sidebar-collapsed"
const closedKey = "observebase-sidebar-closed"

const storedClosed = z.array(z.string())

function read(key: string): string | null {
  try {
    return localStorage.getItem(key)
  } catch {
    return null
  }
}

function write(key: string, value: string | null) {
  try {
    if (value === null) localStorage.removeItem(key)
    else localStorage.setItem(key, value)
  } catch {
    return
  }
}

function toggled(parts: readonly string[], part: string): string[] {
  return parts.includes(part)
    ? parts.filter((other) => other !== part)
    : [...parts, part]
}

type SidebarState = {
  width: number
  collapsed: boolean
  heldOpen: boolean
  closed: readonly string[]
  peeking: boolean
  peekOpened: readonly string[]
  panelFolds: number
  setWidth: (width: number) => void
  resetWidth: () => void
  expand: (hiddenForRoom: boolean) => void
  collapse: () => void
  toggleClosed: (part: string) => void
  togglePeekOpened: (part: string) => void
  setPeeking: (peeking: boolean) => void
  foldForPanels: () => () => void
}

export const useSidebarStore = create<SidebarState>((set, get) => ({
  width: parseStoredWidth(read(widthKey)),
  collapsed: read(collapsedKey) === "true",
  heldOpen: false,
  closed: parseJson(storedClosed, read(closedKey), []),
  peeking: false,
  peekOpened: [],
  panelFolds: 0,
  setWidth: (width) => {
    const next = clampSidebarWidth(width)
    write(widthKey, String(next))
    set({ width: next })
  },
  resetWidth: () => get().setWidth(sidebarDefaultWidth),
  expand: (hiddenForRoom) => {
    write(collapsedKey, null)
    set({ collapsed: false, heldOpen: hiddenForRoom })
  },
  collapse: () => {
    write(collapsedKey, "true")
    set({ collapsed: true, heldOpen: false })
  },
  toggleClosed: (part) => {
    const closed = toggled(get().closed, part)
    write(closedKey, closed.length === 0 ? null : JSON.stringify(closed))
    set({ closed })
  },
  togglePeekOpened: (part) =>
    set(({ peekOpened }) => ({ peekOpened: toggled(peekOpened, part) })),
  setPeeking: (peeking) =>
    set(peeking ? { peeking } : { peeking, peekOpened: [] }),
  foldForPanels: () => {
    set((state) => ({ panelFolds: state.panelFolds + 1 }))
    return () => set((state) => ({ panelFolds: state.panelFolds - 1 }))
  },
}))
