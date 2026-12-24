import {
  useEffect,
  useRef,
  useState,
  type KeyboardEvent,
  type PointerEvent,
} from "react"

import { cn } from "@/lib/utils"

import {
  clampWidth,
  draggedWidth,
  maxWidthFor,
  storeWidth,
  type HandleSide,
  type WidthBounds,
} from "./card-width"

const keyStep = 16
const bigKeyStep = 64

type Props = {
  width: number
  bounds: WidthBounds
  onChange: (width: number) => void
  storageKey?: string | undefined
  side?: HandleSide
  label?: string
  fitViewport?: boolean
  className?: string | undefined
}

export function ResizeHandle({
  width,
  bounds,
  onChange,
  storageKey,
  side = "left",
  label = "Resize panel",
  fitViewport = true,
  className,
}: Props) {
  const [dragging, setDragging] = useState(false)
  const start = useRef({ x: 0, width: 0 })
  const latest = useRef(width)
  const viewport = () =>
    fitViewport ? window.innerWidth : Number.POSITIVE_INFINITY

  useEffect(() => {
    if (!dragging) return
    const previous = document.body.style.userSelect
    document.body.style.userSelect = "none"
    return () => {
      document.body.style.userSelect = previous
    }
  }, [dragging])

  function change(next: number) {
    latest.current = clampWidth(next, bounds, viewport())
    onChange(latest.current)
    return latest.current
  }

  function commit(next: number) {
    if (storageKey !== undefined) storeWidth(storageKey, next)
  }

  function changeAndCommit(next: number) {
    commit(change(next))
  }

  function onPointerDown(event: PointerEvent<HTMLDivElement>) {
    if (event.button !== 0) return
    event.currentTarget.setPointerCapture(event.pointerId)
    start.current = { x: event.clientX, width }
    latest.current = width
    setDragging(true)
  }

  function onPointerMove(event: PointerEvent<HTMLDivElement>) {
    if (!dragging) return
    change(
      draggedWidth(side, start.current.width, start.current.x, event.clientX)
    )
  }

  function endDrag(event: PointerEvent<HTMLDivElement>) {
    if (event.currentTarget.hasPointerCapture(event.pointerId)) {
      event.currentTarget.releasePointerCapture(event.pointerId)
    }
    if (!dragging) return
    setDragging(false)
    commit(latest.current)
  }

  function onKeyDown(event: KeyboardEvent<HTMLDivElement>) {
    const step = event.shiftKey ? bigKeyStep : keyStep
    const widen = side === "left" ? "ArrowLeft" : "ArrowRight"
    const narrow = side === "left" ? "ArrowRight" : "ArrowLeft"
    switch (event.key) {
      case widen:
        changeAndCommit(width + step)
        break
      case narrow:
        changeAndCommit(width - step)
        break
      case "Home":
        changeAndCommit(bounds.min)
        break
      case "End":
        changeAndCommit(bounds.max)
        break
      case "Enter":
        changeAndCommit(bounds.initial)
        break
      default:
        return
    }
    event.preventDefault()
  }

  return (
    <div
      role="separator"
      aria-orientation="vertical"
      aria-label={label}
      aria-valuenow={width}
      aria-valuemin={bounds.min}
      aria-valuemax={maxWidthFor(bounds, viewport())}
      tabIndex={0}
      title="Drag to resize, double-click to reset"
      data-dragging={dragging ? "" : undefined}
      className={cn(
        "group absolute inset-y-0 z-10 flex w-2 cursor-col-resize touch-none justify-center outline-none",
        side === "left" ? "-left-1" : "-right-1",
        className
      )}
      onPointerDown={onPointerDown}
      onPointerMove={onPointerMove}
      onPointerUp={endDrag}
      onPointerCancel={endDrag}
      onLostPointerCapture={endDrag}
      onDoubleClick={() => changeAndCommit(bounds.initial)}
      onKeyDown={onKeyDown}
    >
      <span
        aria-hidden="true"
        className="h-full w-0.5 group-hover:bg-primary group-focus-visible:bg-primary group-data-[dragging]:bg-primary"
      />
      <span
        aria-hidden="true"
        className="absolute top-1/2 h-8 w-1.5 -translate-y-1/2 rounded-sm bg-border group-hover:bg-primary group-focus-visible:bg-primary group-focus-visible:outline-2 group-focus-visible:outline-offset-2 group-focus-visible:outline-ring group-data-[dragging]:bg-primary"
      />
    </div>
  )
}
