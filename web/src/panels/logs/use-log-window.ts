import { useCallback, useEffect, useMemo, useRef, useState } from "react"

import { keptHeights, logWindow, rowOffsets } from "./log-window"
import type { LogEntry } from "./logs-model"

const windowAfter = 200
const overscan = 10

function firstBlockSize(
  sizes: readonly ResizeObserverSize[] | undefined
): number | undefined {
  return sizes?.[0]?.blockSize
}

function useRowHeights(enabled: boolean, live: ReadonlySet<string>) {
  const [heights, setHeights] = useState<ReadonlyMap<string, number>>(
    () => new Map()
  )
  const observerRef = useRef<ResizeObserver | null>(null)
  const observed = useRef(new Set<Element>())
  const liveRef = useRef(live)
  useEffect(() => {
    liveRef.current = live
  }, [live])
  useEffect(() => {
    if (!enabled) return
    const pending = new Map<string, number>()
    let frame = 0
    const observer = new ResizeObserver((records) => {
      for (const record of records) {
        const key = record.target.getAttribute("data-key") ?? undefined
        const height = firstBlockSize(record.borderBoxSize)
        if (key !== undefined && height !== undefined) pending.set(key, height)
      }
      if (frame !== 0 || pending.size === 0) return
      frame = requestAnimationFrame(() => {
        frame = 0
        const batch = new Map(pending)
        pending.clear()
        setHeights((current) => keptHeights(current, batch, liveRef.current))
      })
    })
    const elements = observed.current
    observerRef.current = observer
    return () => {
      cancelAnimationFrame(frame)
      observer.disconnect()
      elements.clear()
      observerRef.current = null
    }
  }, [enabled])
  const observeRows = useCallback((list: HTMLUListElement | null) => {
    const observer = observerRef.current
    if (!observer || !list) return
    for (const element of observed.current) {
      if (!element.isConnected) {
        observer.unobserve(element)
        observed.current.delete(element)
      }
    }
    for (const element of list.children) {
      if (!observed.current.has(element)) {
        observer.observe(element)
        observed.current.add(element)
      }
    }
  }, [])
  return { heights, observeRows }
}

function useViewportHeight(element: HTMLDivElement | null) {
  const [height, setHeight] = useState(0)
  useEffect(() => {
    if (!element) return
    const observer = new ResizeObserver(([record]) => {
      if (record) setHeight(record.contentRect.height)
    })
    observer.observe(element)
    return () => observer.disconnect()
  }, [element])
  return height
}

export function useLogWindow(entries: readonly LogEntry[]) {
  const windowed = entries.length > windowAfter
  const [scrollElement, setScrollElement] = useState<HTMLDivElement | null>(
    null
  )
  const [scrollTop, setScrollTop] = useState(0)
  const viewport = useViewportHeight(scrollElement)
  const keys = useMemo(() => entries.map((entry) => entry.key), [entries])
  const liveKeys = useMemo(() => new Set(keys), [keys])
  const { heights, observeRows } = useRowHeights(windowed, liveKeys)
  const listRef = useRef<HTMLUListElement>(null)
  const offsets = useMemo(
    () => (windowed ? rowOffsets(keys, heights) : []),
    [windowed, keys, heights]
  )
  const range = windowed
    ? logWindow({ offsets, scrollTop, viewport, overscan })
    : { start: 0, end: entries.length, before: 0, after: 0 }

  useEffect(() => {
    if (windowed) observeRows(listRef.current)
  })

  return {
    windowed,
    scrollElement,
    setScrollElement,
    setScrollTop,
    viewport,
    keys,
    listRef,
    offsets,
    range,
  }
}

export type LogWindow = ReturnType<typeof useLogWindow>
