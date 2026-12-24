import { useCallback, type RefObject } from "react"

const bodyViewport = ".ag-grid-viewport"

export function scrollsSideways(viewport: Element | null): boolean {
  return viewport !== null && viewport.scrollWidth > viewport.clientWidth + 1
}

export function useOverflowCue(ref: RefObject<HTMLElement | null>): () => void {
  return useCallback(() => {
    const element = ref.current
    if (element === null) return
    element.toggleAttribute(
      "data-overflowing",
      scrollsSideways(element.querySelector(bodyViewport))
    )
  }, [ref])
}
