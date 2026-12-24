import type { RefObject } from "react"

export function intoElementRef(
  ref: RefObject<HTMLElement | null> | undefined
): ((node: HTMLElement | null) => void) | undefined {
  if (ref === undefined) return undefined
  return (node) => {
    ref.current = node
  }
}
