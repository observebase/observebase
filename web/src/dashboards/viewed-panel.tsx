import { useLayoutEffect, useRef, useState, type ReactNode } from "react"
import { ArrowLeftIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { panelTitle, type LayoutPanel } from "@/spec"

import type { PanelItem } from "./dashboard-grid"
import { interpolateTitle } from "./rows/interpolate-title"

export type Size = { width: number; height: number }

export function ViewedPanel({
  panel,
  selections,
  renderPanel,
  onBack,
}: {
  panel: LayoutPanel
  selections: PanelItem["selections"]
  renderPanel: (item: PanelItem, size: Size, viewing: true) => ReactNode
  onBack: () => void
}) {
  const box = useRef<HTMLDivElement>(null)
  const [size, setSize] = useState<Size | null>(null)
  useLayoutEffect(() => {
    const element = box.current
    if (!element) return
    const observer = new ResizeObserver(([entry]) => {
      if (entry === undefined) return
      setSize({
        width: Math.floor(entry.contentRect.width),
        height: Math.floor(entry.contentRect.height),
      })
    })
    observer.observe(element)
    return () => observer.disconnect()
  }, [])
  return (
    <div className="flex h-full min-h-[70svh] flex-col gap-2">
      <div>
        <Button variant="ghost" size="sm" onClick={onBack}>
          <ArrowLeftIcon aria-hidden="true" />
          Back to dashboard
        </Button>
      </div>
      <div ref={box} className="min-h-0 flex-1">
        {size
          ? renderPanel(
              {
                kind: "panel",
                key: panel.id,
                panel,
                title: interpolateTitle(panelTitle(panel), selections),
                selections,
                first: true,
                gridPos: panel.gridPos,
              },
              size,
              true
            )
          : null}
      </div>
    </div>
  )
}
