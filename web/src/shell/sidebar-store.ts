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

type SidebarState = {
  width: number
  collapsed: boolean
  closed: readonly string[]
  sheetOpen: boolean
  panelFolds: number
  setWidth: (width: number) => void
  resetWidth: () => void
  setCollapsed: (collapsed: boolean) => void
  toggleClosed: (part: string) => void
  setSheetOpen: (open: boolean) => void
  foldForPanels: () => () => void
}

export const useSidebarStore = create<SidebarState>((set, get) => ({
  width: parseStoredWidth(read(widthKey)),
  collapsed: read(collapsedKey) === "true",
  closed: parseJson(storedClosed, read(closedKey), []),
  sheetOpen: false,
  panelFolds: 0,
  setWidth: (width) => {
    const next = clampSidebarWidth(width)
    write(widthKey, String(next))
    set({ width: next })
  },
  resetWidth: () => get().setWidth(sidebarDefaultWidth),
  setCollapsed: (collapsed) => {
    write(collapsedKey, collapsed ? "true" : null)
    set({ collapsed })
  },
  toggleClosed: (part) => {
    const closed = get().closed.includes(part)
      ? get().closed.filter((other) => other !== part)
      : [...get().closed, part]
    write(closedKey, closed.length === 0 ? null : JSON.stringify(closed))
    set({ closed })
  },
  setSheetOpen: (sheetOpen) => set({ sheetOpen }),
  foldForPanels: () => {
    set((state) => ({ panelFolds: state.panelFolds + 1 }))
    return () => set((state) => ({ panelFolds: state.panelFolds - 1 }))
  },
}))
