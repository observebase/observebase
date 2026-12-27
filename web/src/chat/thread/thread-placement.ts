import { useViewportWidth } from "@/activity/activity-store"
import { pageAndPanelsFit } from "@/components/dock/panel-room"
import { rightPanelMin } from "@/components/dock/panel-width"
import { useNarrow } from "@/lib/use-narrow"
import { shownSidebarWidth } from "@/runs/evidence-rail-model"
import { useSidebarStore } from "@/shell/sidebar-store"
import { sidebarCollapsedWidth } from "@/shell/sidebar-width"
import { useFoldedByWidth } from "@/shell/use-folded"

export type ThreadPlacement = {
  at: "beside" | "instead" | "phone"
  foldsSidebar: boolean
}

export function threadPlacement({
  phone,
  viewport,
  sidebar,
  otherPanels,
}: {
  phone: boolean
  viewport: number
  sidebar: number
  otherPanels: readonly number[]
}): ThreadPlacement {
  if (phone) return { at: "phone", foldsSidebar: false }
  const panels = [...otherPanels, rightPanelMin]
  if (pageAndPanelsFit(viewport - sidebar, panels)) {
    return { at: "beside", foldsSidebar: false }
  }
  return pageAndPanelsFit(viewport - sidebarCollapsedWidth, panels)
    ? { at: "beside", foldsSidebar: true }
    : { at: "instead", foldsSidebar: false }
}

export function useThreadPlacement({
  otherPanels = [],
  rail = false,
}: { otherPanels?: readonly number[]; rail?: boolean } = {}): ThreadPlacement {
  const phone = useNarrow()
  const viewport = useViewportWidth()
  const foldedByWidth = useFoldedByWidth()
  const width = useSidebarStore((state) => state.width)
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
  })
}
