import { useEffect } from "react"

import { pageHasFocus, rowStep } from "@/shortcuts/row-keys"

function firstLogRow(root: ParentNode): HTMLElement | null {
  return root.querySelector<HTMLElement>("ul[data-logs-count] > li > button")
}

export function useFirstRowShortcut() {
  useEffect(() => {
    function onKeyDown(event: KeyboardEvent) {
      if (rowStep(event) !== 1 || event.defaultPrevented) return
      if (!pageHasFocus(event.target)) return
      const row = firstLogRow(document)
      if (row === null) return
      event.preventDefault()
      row.focus()
    }
    window.addEventListener("keydown", onKeyDown)
    return () => window.removeEventListener("keydown", onKeyDown)
  }, [])
}
