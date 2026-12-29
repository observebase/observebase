import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useRef,
  type RefObject,
} from "react"

export function useGridName(
  containerRef: RefObject<HTMLElement | null>,
  label: string | undefined,
  labelledBy: string | undefined
): () => void {
  const nameRef = useRef({ label, labelledBy })
  useLayoutEffect(() => {
    nameRef.current = { label, labelledBy }
  })
  const labelGrid = useCallback(() => {
    const grid = containerRef.current?.querySelector("[role=grid]")
    if (grid === null || grid === undefined) return
    const name = nameRef.current
    for (const [attribute, value] of [
      ["aria-label", name.label],
      ["aria-labelledby", name.labelledBy],
    ] as const) {
      if (value === undefined) grid.removeAttribute(attribute)
      else grid.setAttribute(attribute, value)
    }
  }, [containerRef])
  useEffect(labelGrid, [label, labelledBy, labelGrid])
  return labelGrid
}
