import { useEffect, useRef, type PointerEvent, type RefObject } from "react"

import { useSidebarStore } from "./sidebar-store"

const openAfter = 150
const closeAfter = 250
const openMenu = '[aria-haspopup][aria-expanded="true"]'
const inUse = `${openMenu}, [data-panel] :focus-visible`

function isHovered(element: Element | null): boolean {
  return element?.matches(":hover") ?? false
}

export function usePeek(
  sidebar: RefObject<HTMLElement | null>,
  toggle: RefObject<HTMLButtonElement | null>,
  enabled: boolean
) {
  const pointerEvent = useRef<Event | null>(null)
  const pointerInside = useRef(false)

  useEffect(() => {
    if (!enabled) return
    const { setPeeking } = useSidebarStore.getState()
    let timer: number | undefined
    pointerInside.current = isHovered(sidebar.current)
    let dismissed = pointerInside.current

    function open() {
      window.clearTimeout(timer)
      setPeeking(true)
    }

    function close() {
      window.clearTimeout(timer)
      setPeeking(false)
    }

    function closeUnlessInUse() {
      if (sidebar.current?.querySelector(inUse)) {
        timer = window.setTimeout(closeUnlessInUse, closeAfter)
      } else {
        close()
      }
    }

    function schedule(next: () => void, delay: number) {
      window.clearTimeout(timer)
      timer = window.setTimeout(next, delay)
    }

    function onPointerOver(event: globalThis.PointerEvent) {
      if (event.pointerType === "touch") return
      const inside = event === pointerEvent.current
      if (inside === pointerInside.current) return
      if (inside && event.buttons !== 0) return
      pointerInside.current = inside
      if (!inside) {
        dismissed = false
        schedule(closeUnlessInUse, closeAfter)
      } else if (!dismissed) {
        schedule(open, openAfter)
      }
    }

    function onPointerLeave() {
      pointerInside.current = false
      dismissed = false
      schedule(closeUnlessInUse, closeAfter)
    }

    function onPointerDown(event: globalThis.PointerEvent) {
      const root = sidebar.current
      if (event.pointerType !== "touch" || root === null) return
      if (event.target instanceof Node && root.contains(event.target)) return
      if (!root.querySelector(openMenu)) close()
    }

    function onFocusIn(event: FocusEvent) {
      const { target } = event
      if (!(target instanceof Element)) return
      if (pointerInside.current || sidebar.current?.contains(target)) return
      schedule(closeUnlessInUse, closeAfter)
    }

    function onKeyDown(event: KeyboardEvent) {
      if (event.key !== "Escape") return
      if (sidebar.current?.querySelector(openMenu)) return
      dismissed = pointerInside.current
      const panel = sidebar.current?.querySelector("[data-panel]")
      if (panel?.contains(document.activeElement))
        toggle.current?.focus({ preventScroll: true })
      close()
    }

    const keepOpen = useSidebarStore.subscribe((state, before) => {
      if (state.peeking && !before.peeking) window.clearTimeout(timer)
    })
    document.addEventListener("pointerover", onPointerOver)
    document.documentElement.addEventListener("pointerleave", onPointerLeave)
    document.addEventListener("pointerdown", onPointerDown)
    document.addEventListener("focusin", onFocusIn)
    document.addEventListener("keydown", onKeyDown)
    return () => {
      keepOpen()
      close()
      document.removeEventListener("pointerover", onPointerOver)
      document.documentElement.removeEventListener(
        "pointerleave",
        onPointerLeave
      )
      document.removeEventListener("pointerdown", onPointerDown)
      document.removeEventListener("focusin", onFocusIn)
      document.removeEventListener("keydown", onKeyDown)
    }
  }, [enabled, sidebar, toggle])

  return {
    onPointerOver: (event: PointerEvent) => {
      pointerEvent.current = event.nativeEvent
    },
    onNavigate: () => {
      if (pointerInside.current || !enabled) return
      const { activeElement } = document
      if (
        activeElement instanceof HTMLElement &&
        sidebar.current?.contains(activeElement)
      ) {
        activeElement.blur()
      }
      useSidebarStore.getState().setPeeking(false)
    },
  }
}
