import { useViewportWidth } from "@/activity/activity-store"
import { pageAndPanelsFit } from "@/components/dock/panel-room"
import { rightPanelMin } from "@/components/dock/panel-width"
import { useNarrow } from "@/lib/use-narrow"
import { shownSidebarWidth } from "@/runs/evidence-model"
import { useSidebarStore } from "@/shell/sidebar-store"
import { sidebarCollapsedWidth } from "@/shell/sidebar-width"
import { useFoldedByWidth } from "@/shell/use-folded"

import { useThreadLayout, type ThreadLayout } from "./thread-layout"

export type TracePlacement = {
  beside: boolean
  foldsSidebar: boolean
  insteadOfThread: boolean
}

export type ThreadPlacement = {
  at: "beside" | "instead" | "phone"
  foldsSidebar: boolean
  canSwitch: boolean
  trace: TracePlacement
}

const noTracePanel: TracePlacement = {
  beside: false,
  foldsSidebar: false,
  insteadOfThread: false,
}

export function threadPlacement({
  phone,
  viewport,
  sidebar,
  otherPanels,
  layout,
  inPlace = false,
  besideThread = false,
}: {
  phone: boolean
  viewport: number
  sidebar: number
  otherPanels: readonly number[]
  layout: ThreadLayout
  inPlace?: boolean
  besideThread?: boolean
}): ThreadPlacement {
  if (phone) {
    return {
      at: "phone",
      foldsSidebar: false,
      canSwitch: false,
      trace: noTracePanel,
    }
  }
  const room = (panels: readonly number[]) => {
    const fits = pageAndPanelsFit(viewport - sidebar, panels)
    return {
      beside:
        fits || pageAndPanelsFit(viewport - sidebarCollapsedWidth, panels),
      foldsSidebar: !fits,
    }
  }
  const panels = [...otherPanels, rightPanelMin]
  const tracePlace = (nextToThread: boolean): TracePlacement => {
    const afterThread = room([...panels, rightPanelMin])
    if (nextToThread && afterThread.beside) {
      return { ...afterThread, insteadOfThread: false }
    }
    const trace = room(panels)
    return trace.beside
      ? { ...trace, insteadOfThread: nextToThread }
      : noTracePanel
  }
  const thread = room(panels)
  const canSwitch = thread.beside && !inPlace
  return canSwitch && layout === "split"
    ? {
        at: "beside",
        foldsSidebar: thread.foldsSidebar,
        canSwitch,
        trace: tracePlace(true),
      }
    : {
        at: "instead",
        foldsSidebar: false,
        canSwitch,
        trace: tracePlace(besideThread),
      }
}

export function useThreadPlacement({
  otherPanels = [],
  sidebarCollapsed = false,
  inPlace = false,
  besideThread = false,
}: {
  otherPanels?: readonly number[]
  sidebarCollapsed?: boolean
  inPlace?: boolean
  besideThread?: boolean
} = {}): ThreadPlacement {
  const phone = useNarrow()
  const viewport = useViewportWidth()
  const foldedByWidth = useFoldedByWidth()
  const width = useSidebarStore((state) => state.width)
  const layout = useThreadLayout((state) => state.layout)
  const collapsed = useSidebarStore((state) => state.collapsed)
  return threadPlacement({
    phone,
    viewport,
    sidebar: shownSidebarWidth({
      width,
      collapsed,
      folded: sidebarCollapsed || foldedByWidth,
    }),
    otherPanels,
    layout,
    inPlace,
    besideThread,
  })
}
