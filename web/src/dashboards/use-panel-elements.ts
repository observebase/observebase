import { useCallback, useMemo, useRef, useState } from "react"

export function usePanelElements() {
  const panelRef = useRef<HTMLDivElement>(null)
  const bodyRef = useRef<HTMLDivElement>(null)
  const [panelElement, setPanelElement] = useState<HTMLElement | null>(null)
  const [surfaceElement, setSurfaceElement] = useState<HTMLElement | null>(null)
  const attachPanel = useCallback((element: HTMLDivElement | null) => {
    panelRef.current = element
    setPanelElement(element)
  }, [])
  const attachSurface = useCallback(
    (element: HTMLDivElement | null) => setSurfaceElement(element),
    []
  )
  const surfaceRef = useMemo(
    () => ({ current: surfaceElement ?? panelElement }),
    [surfaceElement, panelElement]
  )
  return { panelRef, bodyRef, surfaceRef, attachPanel, attachSurface }
}
