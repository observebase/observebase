import { useEffect, useRef, useState, type PointerEvent } from "react"
import { flushSync } from "react-dom"

const openAfter = 150
const closeAfter = 250
const openMenu = '[aria-haspopup][aria-expanded="true"]'
const inUse = `${openMenu}, :focus-visible`
const expandButton = '[aria-label="Expand sidebar"]'

export function usePeek(enabled: boolean) {
  const [peeking, setPeeking] = useState(false)
  const sidebar = useRef<HTMLElement>(null)
  const pointerInside = useRef<Event | null>(null)

  useEffect(() => {
    if (!enabled) return
    let timer: number | undefined
    let heading: "open" | "closed" = "closed"
    let shown = false
    let dismissed = false

    function settle() {
      if (sidebar.current?.querySelector(inUse)) {
        timer = window.setTimeout(settle, closeAfter)
        return
      }
      shown = heading === "open"
      setPeeking(shown)
    }

    function head(next: "open" | "closed") {
      if (heading === next) return
      heading = next
      window.clearTimeout(timer)
      timer = window.setTimeout(
        settle,
        next === "open" ? openAfter : closeAfter
      )
    }

    function close() {
      window.clearTimeout(timer)
      heading = "closed"
      shown = false
      setPeeking(false)
    }

    function onPointerDown() {
      if (heading === "open" && !shown) close()
    }

    function onPointerOver(event: globalThis.PointerEvent) {
      if (event.pointerType === "touch") return
      const inside = event === pointerInside.current
      if (inside && event.buttons !== 0) return
      if (!inside) dismissed = false
      if (!dismissed) head(inside ? "open" : "closed")
    }

    function onPointerLeave() {
      dismissed = false
      head("closed")
    }

    function onKeyDown(event: KeyboardEvent) {
      if (event.key !== "Escape" || !shown) return
      const root = sidebar.current
      if (root?.querySelector(openMenu)) return
      const heldFocus = root?.contains(document.activeElement)
      dismissed = true
      flushSync(close)
      if (heldFocus) root?.querySelector<HTMLElement>(expandButton)?.focus()
    }

    document.addEventListener("pointerover", onPointerOver)
    document.documentElement.addEventListener("pointerleave", onPointerLeave)
    document.addEventListener("pointerdown", onPointerDown)
    document.addEventListener("keydown", onKeyDown)
    return () => {
      window.clearTimeout(timer)
      setPeeking(false)
      document.removeEventListener("pointerover", onPointerOver)
      document.documentElement.removeEventListener(
        "pointerleave",
        onPointerLeave
      )
      document.removeEventListener("pointerdown", onPointerDown)
      document.removeEventListener("keydown", onKeyDown)
    }
  }, [enabled])

  return {
    peeking: enabled && peeking,
    sidebar,
    onPointerOver: (event: PointerEvent) => {
      pointerInside.current = event.nativeEvent
    },
  }
}
