import { useEffect, useState } from "react"

import { scopedKey } from "@/lib/scoped-storage"

import { storedWidth, type WidthBounds } from "./card-width"

export const rightPanelWidth = 520
export const railPanelWidth = 384
export const rightPanelMin = 360
export const dashboardColumnMin = 560
const rightPanelShare = 0.6

export type PanelSize = {
  kind: string
  name: string
  initial?: number
  bounds?: WidthBounds
}

export function rightPanelBounds(
  initial: number,
  area: number,
  reserve = 0
): WidthBounds {
  const max = Math.max(
    rightPanelMin,
    Math.min(Math.floor(area * rightPanelShare), area - reserve)
  )
  return {
    min: rightPanelMin,
    max,
    initial: Math.min(max, Math.max(rightPanelMin, initial)),
  }
}

export function sizeBounds(
  size: PanelSize,
  area: number,
  reserve = 0
): WidthBounds {
  return (
    size.bounds ??
    rightPanelBounds(size.initial ?? rightPanelWidth, area, reserve)
  )
}

export function panelWidthKey(kind: string): string | null {
  return scopedKey(`observebase-panel-width-${kind}`)
}

export function rememberedWidth(kind: string, bounds: WidthBounds): number {
  const key = panelWidthKey(kind)
  return key === null ? bounds.initial : storedWidth(key, bounds)
}

export function usePanelWidth(kind: string, bounds: WidthBounds) {
  const [dragged, setDragged] = useState<{ kind: string; width: number }>()
  const width =
    dragged?.kind === kind
      ? Math.min(bounds.max, Math.max(bounds.min, dragged.width))
      : rememberedWidth(kind, bounds)
  return {
    width,
    storageKey: panelWidthKey(kind) ?? undefined,
    setWidth: (next: number) => setDragged({ kind, width: next }),
  }
}

function layoutParent(element: HTMLElement): HTMLElement | null {
  let parent = element.parentElement
  while (parent !== null && getComputedStyle(parent).display === "contents") {
    parent = parent.parentElement
  }
  return parent
}

export function useAreaWidth(element: HTMLElement | null): number {
  const [area, setArea] = useState(() => window.innerWidth)
  useEffect(() => {
    const parent = element === null ? null : layoutParent(element)
    const measure = () => {
      const width = parent?.clientWidth ?? 0
      setArea(width > 0 ? width : window.innerWidth)
    }
    measure()
    window.addEventListener("resize", measure)
    const observer =
      typeof ResizeObserver === "undefined" ? null : new ResizeObserver(measure)
    if (parent !== null) observer?.observe(parent)
    return () => {
      window.removeEventListener("resize", measure)
      observer?.disconnect()
    }
  }, [element])
  return area
}
