import { useEffect, useState, type RefObject } from "react"

import { rowsMeasured, sizedElements } from "./grid-dom"

export const measuredGiveUpMs = 5000

export function useRowsMeasured(
  ref: RefObject<HTMLElement | null>,
  active: boolean
): boolean {
  const [measured, setMeasured] = useState(false)

  useEffect(() => {
    const element = ref.current
    if (!active || element === null) return
    const watched = new WeakSet<Element>()
    const sizes = new ResizeObserver(() => {
      if (rowsMeasured(element)) finish()
    })
    const watchNew = () => {
      for (const sized of sizedElements(element)) {
        if (watched.has(sized)) continue
        watched.add(sized)
        sizes.observe(sized)
      }
    }
    const additions = new MutationObserver(watchNew)
    const giveUp = setTimeout(finish, measuredGiveUpMs)

    function stop() {
      sizes.disconnect()
      additions.disconnect()
      clearTimeout(giveUp)
    }
    function finish() {
      stop()
      setMeasured(true)
    }

    additions.observe(element, { childList: true, subtree: true })
    watchNew()
    return () => {
      stop()
      setMeasured(false)
    }
  }, [ref, active])

  return !active || measured
}
