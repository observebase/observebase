import { useEffect, useLayoutEffect, useRef } from "react"

import type { LogWindow } from "./use-log-window"

function markedBand(
  scroller: HTMLElement,
  list: HTMLElement | null
): { top: number | undefined; bottom: number | undefined } {
  const row = list?.querySelector<HTMLElement>("[data-marked]")
  if (!row) return { top: undefined, bottom: undefined }
  const top =
    row.getBoundingClientRect().top -
    scroller.getBoundingClientRect().top +
    scroller.scrollTop
  return { top, bottom: top + row.getBoundingClientRect().height }
}

export function useSelectedLineScroll(
  selectedKey: string | null,
  { keys, windowed, offsets, scrollElement, viewport, listRef }: LogWindow
) {
  const scrolledKey = useRef<string | null>(null)
  useEffect(() => {
    if (selectedKey === null) {
      scrolledKey.current = null
      return
    }
    if (scrolledKey.current === selectedKey || !scrollElement) return
    const index = keys.indexOf(selectedKey)
    if (index < 0) return
    scrolledKey.current = selectedKey
    if (!windowed) {
      const row = Array.from(listRef.current?.children ?? []).find(
        (child) => child.getAttribute("data-key") === selectedKey
      )
      if (row && typeof row.scrollIntoView === "function") {
        row.scrollIntoView({ block: "nearest" })
      }
      return
    }
    const top = offsets[index]
    const bottom = offsets[index + 1]
    if (top === undefined || bottom === undefined) return
    const hidden =
      top < scrollElement.scrollTop ||
      bottom > scrollElement.scrollTop + viewport
    if (hidden) scrollElement.scrollTo({ top })
  }, [selectedKey, keys, windowed, offsets, scrollElement, viewport, listRef])
}

export function useMarkedLineCentering(
  firstMarkedKey: string | undefined,
  { keys, windowed, offsets, scrollElement, viewport, listRef }: LogWindow
) {
  const centeredKey = useRef<string | null>(null)
  useLayoutEffect(() => {
    if (
      firstMarkedKey === undefined ||
      scrollElement === null ||
      viewport === 0 ||
      centeredKey.current === firstMarkedKey
    ) {
      return
    }
    const index = keys.indexOf(firstMarkedKey)
    const band = windowed
      ? { top: offsets[index], bottom: offsets[index + 1] }
      : markedBand(scrollElement, listRef.current)
    if (band.top === undefined || band.bottom === undefined) return
    centeredKey.current = firstMarkedKey
    scrollElement.scrollTo({
      top: Math.max(0, (band.top + band.bottom) / 2 - viewport / 2),
    })
  }, [
    firstMarkedKey,
    scrollElement,
    viewport,
    keys,
    windowed,
    offsets,
    listRef,
  ])
}
