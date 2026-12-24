import {
  createContext,
  useCallback,
  useContext,
  useRef,
  useState,
  type KeyboardEvent,
  type PointerEvent,
} from "react"
import { Popover as PopoverPrimitive } from "@base-ui/react/popover"
import { MoveDiagonal2Icon } from "lucide-react"

import { cn } from "@/lib/utils"

import {
  boxStyle,
  draggedBoxSize,
  keyboardBoxSize,
  storeBoxSize,
  storedBoxSize,
  viewportRoom,
  type BoxSize,
  type CanvasBox,
} from "./canvas-box-size"

type Props = {
  measure: () => BoxSize
  onResize: (size: BoxSize) => void
  onSettle: (size: BoxSize) => void
  onReset: () => void
}

type Drag = { x: number; y: number; start: BoxSize; last: BoxSize }

function BoxResizeGrip({ measure, onResize, onSettle, onReset }: Props) {
  const drag = useRef<Drag | null>(null)
  function onPointerDown(event: PointerEvent<HTMLButtonElement>) {
    if (event.button !== 0) return
    event.preventDefault()
    event.currentTarget.setPointerCapture(event.pointerId)
    const start = measure()
    drag.current = { x: event.clientX, y: event.clientY, start, last: start }
  }
  function onPointerMove(event: PointerEvent<HTMLButtonElement>) {
    const held = drag.current
    if (held === null) return
    held.last = draggedBoxSize(
      held.start,
      { x: event.clientX - held.x, y: event.clientY - held.y },
      viewportRoom()
    )
    onResize(held.last)
  }
  function release() {
    const held = drag.current
    if (held === null) return
    drag.current = null
    if (held.last !== held.start) onSettle(held.last)
  }
  function onKeyDown(event: KeyboardEvent<HTMLButtonElement>) {
    const next = keyboardBoxSize(
      measure(),
      event.key,
      event.shiftKey,
      viewportRoom()
    )
    if (next === null) return
    event.preventDefault()
    event.stopPropagation()
    onResize(next)
    onSettle(next)
  }
  return (
    <button
      type="button"
      data-box-grip=""
      aria-label="Resize this box"
      className="absolute right-0 bottom-0 flex size-4 cursor-nwse-resize touch-none items-center justify-center rounded-control text-muted-foreground opacity-60 outline-hidden hover:opacity-100 focus-visible:opacity-100 focus-visible:ring-2 focus-visible:ring-ring motion-safe:transition-opacity motion-safe:duration-100"
      onPointerDown={onPointerDown}
      onPointerMove={onPointerMove}
      onPointerUp={release}
      onPointerCancel={release}
      onDoubleClick={onReset}
      onKeyDown={onKeyDown}
    >
      <MoveDiagonal2Icon aria-hidden="true" className="size-3" />
    </button>
  )
}

const BoxSized = createContext(false)

export function useBoxSized(): boolean {
  return useContext(BoxSized)
}

export function SizedPopup({
  box,
  className,
  children,
  ...props
}: Omit<PopoverPrimitive.Popup.Props, "style" | "className" | "ref"> & {
  box: CanvasBox
  className?: string
}) {
  const popup = useRef<HTMLDivElement | null>(null)
  const [size, setSize] = useState<BoxSize | null>(() => storedBoxSize(box))
  const measure = useCallback((): BoxSize => {
    const shown = popup.current?.getBoundingClientRect()
    return { width: shown?.width ?? 0, height: shown?.height ?? 0 }
  }, [])
  return (
    <PopoverPrimitive.Popup
      {...props}
      ref={popup}
      data-sized={size === null ? undefined : ""}
      style={boxStyle(box, size)}
      className={cn(
        "relative flex max-h-(--available-height) flex-col rounded-card border border-border bg-popover text-popover-foreground outline-hidden",
        size !== null && "overflow-hidden",
        className
      )}
    >
      <BoxSized value={size !== null}>{children}</BoxSized>
      <BoxResizeGrip
        measure={measure}
        onResize={setSize}
        onSettle={(settled) => storeBoxSize(box, settled)}
        onReset={() => {
          setSize(null)
          storeBoxSize(box, null)
        }}
      />
    </PopoverPrimitive.Popup>
  )
}
