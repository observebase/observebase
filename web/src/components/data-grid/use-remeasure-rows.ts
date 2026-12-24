import type { GridApi } from "ag-grid-community"
import { useCallback, useEffect, useRef, type RefObject } from "react"

export const remeasureSettleMs = 150

export function useRemeasureRows(
  ref: RefObject<HTMLElement | null>,
  apiRef: RefObject<Pick<GridApi, "resetRowHeights" | "isDestroyed"> | null>,
  active: boolean
): () => void {
  const timerRef = useRef<ReturnType<typeof setTimeout> | undefined>(undefined)
  const activeRef = useRef(active)
  useEffect(() => {
    activeRef.current = active
    return () => {
      activeRef.current = false
    }
  }, [active])

  const remeasure = useCallback(() => {
    if (!activeRef.current) return
    clearTimeout(timerRef.current)
    timerRef.current = setTimeout(() => {
      const api = apiRef.current
      if (api === null || api.isDestroyed()) return
      api.resetRowHeights()
    }, remeasureSettleMs)
  }, [apiRef])

  useEffect(() => {
    const element = ref.current
    if (!active || element === null) return
    let width = element.getBoundingClientRect().width
    const observer =
      typeof ResizeObserver === "undefined"
        ? null
        : new ResizeObserver(() => {
            const next = element.getBoundingClientRect().width
            if (next === width) return
            width = next
            remeasure()
          })
    observer?.observe(element)
    if ("fonts" in document) void document.fonts.ready.then(remeasure)
    return () => {
      clearTimeout(timerRef.current)
      observer?.disconnect()
    }
  }, [ref, active, remeasure])

  return remeasure
}
