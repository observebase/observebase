import { useEffect, useRef, useState } from "react"

export function useMeasuredWidth() {
  const containerRef = useRef<HTMLDivElement>(null)
  const [width, setWidth] = useState<number | null>(null)
  useEffect(() => {
    const node = containerRef.current
    if (node === null) return
    const measure = (next: number) => setWidth(Math.round(next))
    measure(node.clientWidth)
    const observer = new ResizeObserver(([entry]) => {
      if (entry !== undefined) measure(entry.contentRect.width)
    })
    observer.observe(node)
    return () => observer.disconnect()
  }, [])
  return { containerRef, width: width ?? 0, mounted: width !== null }
}
