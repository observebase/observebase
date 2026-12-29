import { useEffect, useState, type PointerEvent } from "react"

import { zoomFromDrag, type Zoom } from "@/traces/minimap"

type Drag = { anchor: number; x: number; left: number; width: number }

export function useZoomDrag(
  zoom: Zoom,
  onZoom: ((zoom: Zoom) => void) | undefined
) {
  const [drag, setDrag] = useState<Drag | null>(null)
  const dragging = drag !== null

  useEffect(() => {
    if (!dragging) return
    const cancel = (event: globalThis.KeyboardEvent) => {
      if (event.key === "Escape") setDrag(null)
    }
    window.addEventListener("keydown", cancel)
    return () => window.removeEventListener("keydown", cancel)
  }, [dragging])

  function release(event: PointerEvent<HTMLElement>) {
    if (event.currentTarget.hasPointerCapture(event.pointerId)) {
      event.currentTarget.releasePointerCapture(event.pointerId)
    }
  }

  const handlers = onZoom
    ? {
        onPointerDown(event: PointerEvent<HTMLElement>) {
          if (event.button !== 0) return
          const rect = event.currentTarget.getBoundingClientRect()
          event.currentTarget.setPointerCapture(event.pointerId)
          const x = event.clientX - rect.left
          setDrag({ anchor: x, x, left: rect.left, width: rect.width })
        },
        onPointerMove(event: PointerEvent<HTMLElement>) {
          const x = event.clientX
          setDrag((current) =>
            current ? { ...current, x: x - current.left } : current
          )
        },
        onPointerUp(event: PointerEvent<HTMLElement>) {
          release(event)
          if (drag) {
            const next = zoomFromDrag(drag.anchor, drag.x, drag.width, zoom)
            if (next) onZoom(next)
          }
          setDrag(null)
        },
        onPointerCancel(event: PointerEvent<HTMLElement>) {
          release(event)
          setDrag(null)
        },
      }
    : {}
  const selection =
    drag && drag.width > 0
      ? {
          left: Math.min(drag.anchor, drag.x) / drag.width,
          width: Math.abs(drag.x - drag.anchor) / drag.width,
        }
      : null
  return { handlers, selection }
}

export function DragSelection({
  selection,
}: {
  selection: { left: number; width: number } | null
}) {
  if (!selection) return null
  return (
    <div
      aria-hidden="true"
      className="pointer-events-none absolute inset-y-0 border-x border-ring bg-selection/40"
      style={{
        left: `${selection.left * 100}%`,
        width: `${selection.width * 100}%`,
      }}
    />
  )
}
