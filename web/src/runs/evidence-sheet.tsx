import { useRef, type PointerEvent, type ReactNode } from "react"
import { Dialog } from "@base-ui/react/dialog"
import { XIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import {
  Sheet,
  SheetClose,
  SheetDescription,
  SheetTitle,
} from "@/components/ui/sheet"

import {
  sheetDismisses,
  sheetDrag,
  sheetDragStarts,
} from "./evidence-sheet-model"

export const sheetGrabAttribute = "data-sheet-grab"

type Drag = { pointerId: number; startY: number; moving: boolean }

function grabbed(target: EventTarget): boolean {
  return (
    target instanceof Element &&
    target.closest(`[${sheetGrabAttribute}]`) !== null
  )
}

export function EvidenceSheet({
  open,
  held,
  description,
  onDismiss,
  initialFocus,
  children,
}: {
  open: boolean
  held: boolean
  description: string
  onDismiss: () => void
  initialFocus: () => HTMLElement | true
  children: ReactNode
}) {
  const popup = useRef<HTMLDivElement>(null)
  const lastFocused = useRef<HTMLElement | null>(null)
  const drag = useRef<Drag | null>(null)

  function settle(element: HTMLElement) {
    element.style.transform = ""
    element.style.transition = ""
  }

  function onPointerDown(event: PointerEvent<HTMLDivElement>) {
    if (!event.isPrimary || event.button !== 0 || !grabbed(event.target)) {
      return
    }
    drag.current = {
      pointerId: event.pointerId,
      startY: event.clientY,
      moving: false,
    }
  }

  function onPointerMove(event: PointerEvent<HTMLDivElement>) {
    const current = drag.current
    const element = popup.current
    if (current?.pointerId !== event.pointerId || element === null) return
    const distance = sheetDrag(current.startY, event.clientY)
    if (!current.moving) {
      if (!sheetDragStarts(distance)) return
      current.moving = true
      element.setPointerCapture(event.pointerId)
    }
    element.style.transition = "none"
    element.style.transform = `translateY(${String(distance)}px)`
  }

  function onPointerEnd(event: PointerEvent<HTMLDivElement>) {
    const current = drag.current
    const element = popup.current
    if (current?.pointerId !== event.pointerId || element === null) return
    drag.current = null
    if (!current.moving) return
    const distance =
      event.type === "pointercancel"
        ? 0
        : sheetDrag(current.startY, event.clientY)
    if (sheetDismisses(distance, element.offsetHeight)) {
      onDismiss()
      return
    }
    settle(element)
  }

  return (
    <Sheet
      open={open}
      onOpenChange={(next, details) => {
        if (next) return
        const target = details.event.target
        if (
          details.reason === "escape-key" &&
          !(target instanceof Node && popup.current?.contains(target) === true)
        ) {
          details.cancel()
          return
        }
        onDismiss()
      }}
    >
      <Dialog.Portal keepMounted={open || held}>
        <Dialog.Backdrop className="fixed inset-0 z-50 bg-black/10 transition-opacity duration-(--duration-fast) ease-out data-ending-style:opacity-0 data-ending-style:duration-100 data-starting-style:opacity-0" />
        <Dialog.Popup
          ref={popup}
          initialFocus={() => {
            const last = lastFocused.current
            if (last?.isConnected === true) return last
            return initialFocus()
          }}
          finalFocus={!held}
          onFocus={(event) => {
            const target = event.target
            if (
              target instanceof HTMLElement &&
              event.currentTarget.contains(target)
            ) {
              lastFocused.current = target
            }
          }}
          onPointerDown={onPointerDown}
          onPointerMove={onPointerMove}
          onPointerUp={onPointerEnd}
          onPointerCancel={onPointerEnd}
          className="fixed inset-x-0 bottom-0 z-50 flex h-[86svh] flex-col rounded-t-card border-t bg-background text-sm text-foreground outline-none data-ending-style:opacity-0 data-starting-style:opacity-0 motion-safe:transition-[opacity,transform] motion-safe:duration-(--duration-panel) motion-safe:ease-panel motion-safe:data-ending-style:translate-y-10 motion-safe:data-starting-style:translate-y-10"
        >
          <div
            {...{ [sheetGrabAttribute]: "" }}
            aria-hidden="true"
            className="grid h-5 flex-none touch-none place-items-center"
          >
            <span className="h-1 w-9 rounded-full bg-border" />
          </div>
          <SheetTitle className="sr-only">Evidence</SheetTitle>
          <SheetDescription className="sr-only">{description}</SheetDescription>
          {children}
          <SheetClose
            render={
              <Button
                size="icon"
                className="absolute top-5 right-1 z-10 size-11"
              />
            }
          >
            <XIcon aria-hidden="true" />
            <span className="sr-only">Close</span>
          </SheetClose>
        </Dialog.Popup>
      </Dialog.Portal>
    </Sheet>
  )
}
