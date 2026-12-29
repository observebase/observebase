import { useCallback, useLayoutEffect, useMemo } from "react"

import { rectWithin, surfaceOf, useAnchorPublisher } from "../anchor-layout"
import { clip, type Size } from "../anchors"
import { scrollWithin, visibleBand } from "../list-anchors"
import type { LogAnchorLayout } from "./anchors"
import type { LogEntry } from "./logs-model"
import type { LogWindow } from "./use-log-window"

type LogIndex = {
  byKey: ReadonlyMap<string, LogEntry>
  resolve: (id: string) => string | undefined
}

function logIndex(entries: readonly LogEntry[]): LogIndex {
  const byKey = new Map<string, LogEntry>()
  const byId = new Map<string, string>()
  for (const entry of entries) {
    byKey.set(entry.key, entry)
    const id = clip(entry.key)
    if (!byId.has(id)) byId.set(id, entry.key)
  }
  return { byKey, resolve: (id) => byId.get(id) }
}

function logAnchorLayout(
  scroller: HTMLElement,
  list: HTMLElement,
  { byKey, resolve }: LogIndex,
  body: Size,
  reveal: (key: string) => void
): LogAnchorLayout {
  const root = surfaceOf(scroller)
  const view = rectWithin(scroller, root)
  const lines: LogAnchorLayout["lines"][number][] = []
  for (const element of list.children) {
    const entry = byKey.get(element.getAttribute("data-key") ?? "")
    const rect = visibleBand(rectWithin(element, root), view)
    if (entry === undefined || rect === null) continue
    lines.push({ rect, entry })
  }
  return { body, lines, resolve, reveal }
}

export function useLogAnchors(
  entries: readonly LogEntry[],
  { keys, windowed, offsets, scrollElement, listRef, range }: LogWindow,
  { width, height }: Size
) {
  const publish = useAnchorPublisher("logs")
  const anchorIndex = useMemo(() => logIndex(entries), [entries])
  const reveal = useCallback(
    (key: string) => {
      const index = keys.indexOf(key)
      if (index < 0 || scrollElement === null) return
      if (windowed) {
        scrollElement.scrollTo({ top: offsets[index] ?? 0 })
        return
      }
      const row = Array.from(listRef.current?.children ?? []).find(
        (child) => child.getAttribute("data-key") === key
      )
      if (row) scrollWithin(scrollElement, row)
    },
    [keys, windowed, offsets, scrollElement, listRef]
  )
  useLayoutEffect(() => {
    const list = listRef.current
    if (scrollElement === null || list === null) {
      publish(null)
      return
    }
    const measure = () =>
      publish(
        logAnchorLayout(
          scrollElement,
          list,
          anchorIndex,
          { width, height },
          reveal
        )
      )
    measure()
    scrollElement.addEventListener("scroll", measure, { passive: true })
    const observer = new ResizeObserver(measure)
    observer.observe(scrollElement)
    observer.observe(list)
    return () => {
      scrollElement.removeEventListener("scroll", measure)
      observer.disconnect()
    }
  }, [
    publish,
    listRef,
    scrollElement,
    anchorIndex,
    range.start,
    range.end,
    reveal,
    width,
    height,
  ])
}
