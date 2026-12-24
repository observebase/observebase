import { useLayoutEffect, useState, type RefObject } from "react"

const markerAttribute = "data-more-below"

export function countBelow(
  bottoms: readonly number[],
  visibleBottom: number
): number {
  return bottoms.filter((bottom) => bottom > visibleBottom + 0.5).length
}

function hiddenCount(region: HTMLElement): number {
  const visibleBottom = region.getBoundingClientRect().top + region.clientHeight
  const bottoms = [...region.children]
    .filter((child) => !child.hasAttribute(markerAttribute))
    .map((child) => child.getBoundingClientRect().bottom)
  return countBelow(bottoms, visibleBottom)
}

export function useHiddenBelow(
  ref: RefObject<HTMLElement | null>,
  content: unknown
): number {
  const [count, setCount] = useState(0)
  useLayoutEffect(() => {
    const region = ref.current
    if (region === null) return
    const measure = () => setCount(hiddenCount(region))
    measure()
    region.addEventListener("scroll", measure, { passive: true })
    const observer = new ResizeObserver(measure)
    observer.observe(region)
    return () => {
      region.removeEventListener("scroll", measure)
      observer.disconnect()
    }
  }, [ref, content])
  return count
}

export function MoreBelow({ count }: { count: number }) {
  if (count === 0) return null
  return (
    <div
      {...{ [markerAttribute]: "" }}
      aria-hidden="true"
      className="pointer-events-none sticky bottom-0 h-0 w-full shrink-0 basis-full"
    >
      <span className="absolute right-0 bottom-0 bg-card pl-1.5 text-xs text-muted-foreground">
        +{count} more
      </span>
    </div>
  )
}
