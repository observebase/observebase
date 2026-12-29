import { useEffect, useRef, type RefObject } from "react"

import { rowHeight } from "./trace-rows"
import type { TraceRows } from "./use-trace-rows"

export function rowSelector(id: string): string {
  return `[data-span-id="${CSS.escape(id)}"]`
}

export function useDetailHeight(
  openId: string | null,
  { detailRendered, setDetailHeight }: TraceRows
): RefObject<HTMLDivElement | null> {
  const detailRef = useRef<HTMLDivElement>(null)
  useEffect(() => {
    const node = detailRef.current
    if (!node) return
    const observer = new ResizeObserver(() =>
      setDetailHeight(node.getBoundingClientRect().height)
    )
    observer.observe(node)
    return () => observer.disconnect()
  }, [openId, detailRendered, setDetailHeight])
  return detailRef
}

export function useOpenSpanScroll(
  listRef: RefObject<HTMLDivElement | null>,
  openId: string | null,
  firstOpenId: string | null | undefined,
  { openIndex, range }: TraceRows,
  height: number
) {
  const scrolledTo = useRef<string | null>(null)
  const initialOpenId = useRef(firstOpenId ?? null)
  useEffect(() => {
    const list = listRef.current
    if (!list || openId === null || scrolledTo.current === openId) return
    const row = list.querySelector(rowSelector(openId))
    if (row) {
      row.scrollIntoView({
        block: openId === initialOpenId.current ? "center" : "nearest",
      })
      scrolledTo.current = openId
    } else if (openIndex >= 0) {
      list.scrollTop = Math.max(openIndex * rowHeight - height / 2, 0)
    }
  }, [listRef, openId, openIndex, range.start, range.end, height])
}
