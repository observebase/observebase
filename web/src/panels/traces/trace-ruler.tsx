import { useElementSize } from "@/lib/use-element-size"
import { cn } from "@/lib/utils"
import type { Zoom } from "@/traces/minimap"

import { niceTicks, tickAnchor, tickLimit, type TickAnchor } from "./ruler"
import { spanColumns } from "./trace-rows"
import type { TraceViewProps } from "./traces-panel"
import { DragSelection, useZoomDrag } from "./zoom-drag"

const tickClass: Record<TickAnchor, string> = {
  start: "left-0",
  middle: "-translate-x-1/2",
  end: "right-0",
}

export function TraceRuler({
  model,
  zoom,
  onZoom,
}: {
  model: TraceViewProps["model"]
  zoom: Zoom
  onZoom: ((zoom: Zoom) => void) | undefined
}) {
  const windowMs = (zoom.end - zoom.start) * model.duration
  const { ref: tickRef, width: tickWidth } = useElementSize<HTMLDivElement>()
  const windowStartMs = zoom.start * model.duration
  const ticks = niceTicks(
    windowMs,
    tickWidth > 0 ? tickLimit(tickWidth) : undefined,
    windowStartMs
  )
  const drag = useZoomDrag(zoom, onZoom)
  return (
    <div
      className={cn(
        "sticky top-0 z-10 grid border-b border-border bg-background text-xs text-muted-foreground",
        spanColumns
      )}
    >
      <span className="px-2 py-1 narrow:sr-only">Service and operation</span>
      <div
        className={cn(
          "relative h-6 px-2 narrow:col-span-2 narrow:col-start-1",
          onZoom && "cursor-col-resize touch-none select-none"
        )}
        aria-hidden="true"
        {...drag.handlers}
      >
        <div ref={tickRef} className="relative h-full">
          {ticks.map((tick) => {
            const anchor = tickAnchor(tick, windowMs, tickWidth)
            return (
              <span
                key={tick}
                className={cn(
                  "absolute top-1 whitespace-nowrap tabular-nums",
                  tickClass[anchor]
                )}
                style={
                  anchor === "middle"
                    ? { left: `${(tick / windowMs) * 100}%` }
                    : undefined
                }
              >
                {model.formatDuration(windowStartMs + tick)}
              </span>
            )
          })}
          <DragSelection selection={drag.selection} />
        </div>
      </div>
    </div>
  )
}
