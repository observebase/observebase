import type { GridApi } from "ag-grid-community"
import { useCallback, useLayoutEffect, useRef, type RefObject } from "react"

import type { GridLayout } from "./layout"

export function useKeepScroll<T>(
  containerRef: RefObject<HTMLElement | null>,
  apiRef: RefObject<GridApi<T> | null>,
  layoutRef: RefObject<GridLayout>,
  keepScrollOnPrepend: boolean
) {
  const anchorRef = useRef<{
    id: string
    offset: number
    rowTop: number
  } | null>(null)
  const keepRef = useRef(keepScrollOnPrepend)
  useLayoutEffect(() => {
    keepRef.current = keepScrollOnPrepend
  })
  const anchorFirstRow = useCallback(() => {
    const api = apiRef.current
    anchorRef.current = null
    if (!keepRef.current || layoutRef.current !== "normal") return
    if (api === null || api.isDestroyed()) return
    const top = api.getVerticalPixelRange().top
    const node = api.getDisplayedRowAtIndex(api.getFirstDisplayedRowIndex())
    if (top <= 0 || node?.id == null || node.rowTop === null) return
    anchorRef.current = {
      id: node.id,
      offset: node.rowTop - top,
      rowTop: node.rowTop,
    }
  }, [apiRef, layoutRef])
  const restoreAnchor = useCallback(() => {
    const api = apiRef.current
    const anchor = anchorRef.current
    if (anchor === null || api === null || api.isDestroyed()) return
    const node = api.getRowNode(anchor.id)
    const viewport =
      containerRef.current?.querySelector<HTMLElement>(".ag-grid-viewport")
    if (node?.rowTop == null || node.rowTop < anchor.rowTop) {
      anchorRef.current = null
      return
    }
    if (node.rowTop === anchor.rowTop || viewport == null) return
    viewport.scrollTop = node.rowTop - anchor.offset
    viewport.dispatchEvent(new Event("scroll"))
  }, [containerRef, apiRef])
  return { anchorFirstRow, restoreAnchor }
}
