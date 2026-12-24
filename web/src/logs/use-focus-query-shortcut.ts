import { useEffect, useRef } from "react"

import { isEditableTarget } from "@/lib/shortcuts"

const openPopup = '[role="dialog"], [role="alertdialog"]'

export function useFocusQueryShortcut(focusQuery: () => void) {
  const latest = useRef(focusQuery)
  useEffect(() => {
    latest.current = focusQuery
  })
  useEffect(() => {
    function onKeyDown(event: KeyboardEvent) {
      if (
        event.key !== "/" ||
        event.defaultPrevented ||
        event.repeat ||
        event.ctrlKey ||
        event.metaKey ||
        event.altKey ||
        isEditableTarget(event.target) ||
        document.querySelector(openPopup) !== null
      ) {
        return
      }
      event.preventDefault()
      latest.current()
    }
    window.addEventListener("keydown", onKeyDown)
    return () => window.removeEventListener("keydown", onKeyDown)
  }, [])
}
