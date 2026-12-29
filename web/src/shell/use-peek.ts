import { useEffect, useRef, useState, type PointerEvent } from "react"

const openAfter = 150
const closeAfter = 250
const inUse = '[aria-haspopup][aria-expanded="true"], :focus-visible'

export function usePeek(enabled: boolean) {
  const [peeking, setPeeking] = useState(false)
  const sidebar = useRef<HTMLElement>(null)
  const pointerInside = useRef<Event | null>(null)

  useEffect(() => {
    if (!enabled) return
    let timer: number | undefined
    let heading: "open" | "closed" = "closed"
    let dismissed = false

    function head(next: "open" | "closed") {
      if (heading === next) return
      heading = next
      window.clearTimeout(timer)
      timer = window.setTimeout(
        () => {
          if (sidebar.current?.querySelector(inUse)) {
            heading = next === "open" ? "closed" : "open"
            return
          }
          setPeeking(next === "open")
        },
        next === "open" ? openAfter : closeAfter
      )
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
      if (event.key !== "Escape" || heading === "closed") return
      if (sidebar.current?.querySelector(inUse)) return
      dismissed = true
      heading = "closed"
      window.clearTimeout(timer)
      setPeeking(false)
    }

    document.addEventListener("pointerover", onPointerOver)
    document.documentElement.addEventListener("pointerleave", onPointerLeave)
    document.addEventListener("keydown", onKeyDown)
    return () => {
      window.clearTimeout(timer)
      setPeeking(false)
      document.removeEventListener("pointerover", onPointerOver)
      document.documentElement.removeEventListener(
        "pointerleave",
        onPointerLeave
      )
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
