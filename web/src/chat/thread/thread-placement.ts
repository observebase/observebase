import { useViewportWidth } from "@/activity/activity-store"
import { pageAndPanelsFit } from "@/components/dock/panel-room"
import { rightPanelMin } from "@/components/dock/panel-width"
import { useNarrow } from "@/lib/use-narrow"
import { shownSidebarWidth } from "@/runs/evidence-rail-model"
import { useSidebarStore } from "@/shell/sidebar-store"
import { sidebarCollapsedWidth } from "@/shell/sidebar-width"
import { useFoldedByWidth } from "@/shell/use-folded"

import { useThreadLayout, type ThreadLayout } from "./thread-layout"

export type ThreadPlacement = {
  at: "beside" | "instead" | "phone"
  foldsSidebar: boolean
  canSwitch: boolean
}

export function threadPlacement({
  phone,
  viewport,
  sidebar,
  otherPanels,
  layout,
}: {
  phone: boolean
  viewport: number
  sidebar: number
  otherPanels: readonly number[]
  layout: ThreadLayout
}): ThreadPlacement {
  if (phone) return { at: "phone", foldsSidebar: false, canSwitch: false }
  const panels = [...otherPanels, rightPanelMin]
  const fits = pageAndPanelsFit(viewport - sidebar, panels)
  const canSwitch =
    fits || pageAndPanelsFit(viewport - sidebarCollapsedWidth, panels)
  return canSwitch && layout === "split"
    ? { at: "beside", foldsSidebar: !fits, canSwitch }
    : { at: "instead", foldsSidebar: false, canSwitch }
}

export function useThreadPlacement({
  otherPanels = [],
  rail = false,
}: { otherPanels?: readonly number[]; rail?: boolean } = {}): ThreadPlacement {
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
      folded: rail || foldedByWidth,
    }),
    otherPanels,
    layout,
  })
}
