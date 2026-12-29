import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  type RefObject,
} from "react"

import { rectWithin, surfaceOf, useAnchorPublisher } from "../anchor-layout"
import { clip } from "../anchors"
import { visibleBand } from "../list-anchors"
import type { SpanAnchorLayout } from "./anchors"
import type { Row } from "./fold"
import type { Span } from "./trace-model"
import { rowHeight } from "./trace-rows"
import type { TraceRows } from "./use-trace-rows"
import type { TraceState } from "./use-trace-state"

type SpanIndex = {
  drawn: ReadonlyMap<string, Span>
  resolve: (id: string) => string | undefined
}

function spanIndex(known: readonly Span[], rows: readonly Row[]): SpanIndex {
  const drawn = new Map<string, Span>()
  for (const row of rows) {
    if (row.kind === "span") drawn.set(row.span.id, row.span)
  }
  const byId = new Map<string, string>()
  for (const { id } of known) {
    const clipped = clip(id)
    if (!byId.has(clipped)) byId.set(clipped, id)
  }
  return { drawn, resolve: (id) => byId.get(id) }
}

function spanAnchorLayout(
  scroller: HTMLElement,
  { drawn, resolve }: SpanIndex,
  reveal: (id: string) => void
): SpanAnchorLayout {
  const root = surfaceOf(scroller)
  const { width, height } = root.getBoundingClientRect()
  const area = rectWithin(scroller, root)
  const ruler = scroller.firstElementChild
  const below =
    ruler === null
      ? area.y
      : rectWithin(ruler, root).y + rectWithin(ruler, root).height
  const view = { ...area, y: below, height: area.y + area.height - below }
  const spans: SpanAnchorLayout["spans"][number][] = []
  for (const item of scroller.querySelectorAll<HTMLElement>(
    "li[data-span-id]"
  )) {
    const span = drawn.get(item.dataset.spanId ?? "")
    const rect = visibleBand(
      rectWithin(item.firstElementChild ?? item, root),
      view
    )
    if (span === undefined || rect === null) continue
    spans.push({ rect, span })
  }
  return { body: { width, height }, spans, resolve, reveal }
}

export function useSpanAnchors(
  listRef: RefObject<HTMLDivElement | null>,
  { openId, uncover }: TraceState,
  { filtered: { spans }, rows, range, inline, detailHeight }: TraceRows,
  width: number,
  height: number
) {
  const publish = useAnchorPublisher("traces")
  const anchorIndex = useMemo(() => spanIndex(spans, rows), [spans, rows])
  const revealPending = useRef<string | null>(null)
  const scrollToSpan = useCallback(
    (id: string) => {
      const list = listRef.current
      const indexOf = (target: string | null) =>
        rows.findIndex((row) => row.kind === "span" && row.span.id === target)
      const index = indexOf(id)
      if (list === null || index < 0) return false
      const opened = inline ? indexOf(openId) : -1
      const top =
        index * rowHeight + (opened >= 0 && opened < index ? detailHeight : 0)
      list.scrollTop = Math.max(top - height / 2, 0)
      return true
    },
    [listRef, rows, inline, openId, detailHeight, height]
  )
  useEffect(() => {
    const id = revealPending.current
    if (id !== null && scrollToSpan(id)) revealPending.current = null
  }, [scrollToSpan])
  const reveal = useCallback(
    (id: string) => {
      if (uncover(id)) revealPending.current = id
      else scrollToSpan(id)
    },
    [uncover, scrollToSpan]
  )
  useLayoutEffect(() => {
    const list = listRef.current
    if (list === null) {
      publish(null)
      return
    }
    const measure = () => publish(spanAnchorLayout(list, anchorIndex, reveal))
    measure()
    list.addEventListener("scroll", measure, { passive: true })
    return () => list.removeEventListener("scroll", measure)
  }, [
    listRef,
    publish,
    reveal,
    anchorIndex,
    range.start,
    range.end,
    openId,
    detailHeight,
    width,
    height,
  ])
}
