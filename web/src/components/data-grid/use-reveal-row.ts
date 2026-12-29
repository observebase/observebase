import type { GridApi } from "ag-grid-community"
import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useRef,
  type RefObject,
} from "react"

import type { GridLayout } from "./layout"

export function useRevealRow<T>(
  containerRef: RefObject<HTMLElement | null>,
  apiRef: RefObject<GridApi<T> | null>,
  layoutRef: RefObject<GridLayout>,
  revealRowId: string | null
): () => void {
  const revealRef = useRef(revealRowId)
  useLayoutEffect(() => {
    revealRef.current = revealRowId
  })
  const reveal = useCallback(() => {
    const id = revealRef.current
    const api = apiRef.current
    if (id === null || api === null || api.isDestroyed()) return
    if (layoutRef.current === "normal") {
      const node = api.getRowNode(id)
      if (node !== undefined) api.ensureNodeVisible(node)
      return
    }
    containerRef.current
      ?.querySelector(`[role=row][row-id="${CSS.escape(id)}"]`)
      ?.scrollIntoView({ block: "nearest" })
  }, [containerRef, apiRef, layoutRef])
  useEffect(reveal, [revealRowId, reveal])
  return reveal
}
