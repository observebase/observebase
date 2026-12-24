import { useCallback, useEffect, useRef, useState } from "react"

import { scrollBehavior, scrollPanelIntoView } from "./scroll-into-view"

const flashMs = 2000

export function useFlashedPanel() {
  const [flashed, setFlashed] = useState<string | null>(null)
  const timer = useRef<number | undefined>(undefined)
  useEffect(() => () => window.clearTimeout(timer.current), [])
  const flashPanel = useCallback((id: string) => {
    scrollPanelIntoView(id, scrollBehavior())
    setFlashed(id)
    window.clearTimeout(timer.current)
    timer.current = window.setTimeout(() => setFlashed(null), flashMs)
  }, [])
  return { flashed, flashPanel }
}
