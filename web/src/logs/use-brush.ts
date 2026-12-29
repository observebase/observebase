import { useRef, useState, type KeyboardEvent, type PointerEvent } from "react"

import {
  brushRange,
  bucketAt,
  moveEdge,
  selectionOf,
  walkBucket,
  type BucketSelection,
} from "./brush"

export function useBrush({
  bucketCount,
  brushable,
  spans,
  onZoom,
}: {
  bucketCount: number
  brushable: boolean
  spans: Parameters<typeof brushRange>[0]
  onZoom: (range: { from: string; to: string }) => void
}) {
  const [hover, setHover] = useState<number | null>(null)
  const [drag, setDrag] = useState<{ anchor: number; to: number } | null>(null)
  const [selection, setSelection] = useState<BucketSelection | null>(null)
  const extendFrom = useRef<number | null>(null)

  const preview = drag
    ? {
        from: Math.min(drag.anchor, drag.to),
        to: Math.max(drag.anchor, drag.to),
      }
    : selection

  function bucketUnder(event: PointerEvent<HTMLDivElement>): number {
    const rect = event.currentTarget.getBoundingClientRect()
    return bucketAt(event.clientX - rect.left, rect.width, bucketCount)
  }

  function release(event: PointerEvent<HTMLDivElement>) {
    if (event.currentTarget.hasPointerCapture(event.pointerId)) {
      event.currentTarget.releasePointerCapture(event.pointerId)
    }
  }

  function onPointerDown(event: PointerEvent<HTMLDivElement>) {
    if (!brushable || event.button !== 0) return
    event.currentTarget.setPointerCapture(event.pointerId)
    const index = bucketUnder(event)
    setDrag({ anchor: index, to: index })
  }

  function onPointerMove(event: PointerEvent<HTMLDivElement>) {
    const index = bucketUnder(event)
    setHover(index)
    setDrag((current) => (current ? { ...current, to: index } : current))
  }

  function onPointerUp(event: PointerEvent<HTMLDivElement>) {
    release(event)
    if (drag === null) return
    setSelection(selectionOf(drag.anchor, drag.to))
    extendFrom.current = null
    setDrag(null)
  }

  function onPointerCancel(event: PointerEvent<HTMLDivElement>) {
    release(event)
    setDrag(null)
  }

  function onKeyDown(event: KeyboardEvent<HTMLDivElement>) {
    if (event.key === "Escape") {
      if (drag === null && selection === null) return
      event.preventDefault()
      setDrag(null)
      setSelection(null)
      return
    }
    const next = walkBucket(event.key, hover, bucketCount)
    if (next === null) return
    event.preventDefault()
    setHover(next)
    if (!event.shiftKey || !brushable) {
      extendFrom.current = null
      return
    }
    const anchor = extendFrom.current ?? hover ?? next
    extendFrom.current = anchor
    setSelection(selectionOf(anchor, next))
  }

  function onHandleKeyDown(
    event: KeyboardEvent<HTMLButtonElement>,
    edge: "from" | "to"
  ) {
    if (selection === null) return
    if (event.key !== "ArrowLeft" && event.key !== "ArrowRight") return
    event.preventDefault()
    setSelection(
      moveEdge(selection, edge, event.key === "ArrowLeft" ? -1 : 1, bucketCount)
    )
  }

  function zoom() {
    if (selection === null) return
    const range = brushRange(spans, selection.from, selection.to)
    if (range === null) return
    setSelection(null)
    onZoom(range)
  }

  return {
    hover,
    dragging: drag !== null,
    selection,
    preview,
    zoom,
    clear: () => setSelection(null),
    onHandleKeyDown,
    handlers: {
      onPointerDown,
      onPointerMove,
      onPointerUp,
      onPointerCancel,
      onPointerLeave: () => setHover(null),
      onBlur: () => setHover(null),
      onKeyDown,
    },
  }
}
