import type { RowWindow } from "../traces/trace-model"

const estimatedRowHeight = 28

export function rowOffsets(
  keys: readonly string[],
  heights: ReadonlyMap<string, number>,
  estimate = estimatedRowHeight
): number[] {
  const offsets = [0]
  let total = 0
  for (const key of keys) {
    total += heights.get(key) ?? estimate
    offsets.push(total)
  }
  return offsets
}

export function keptHeights(
  current: ReadonlyMap<string, number>,
  measured: ReadonlyMap<string, number>,
  live: ReadonlySet<string>
): ReadonlyMap<string, number> {
  const stale = [...current.keys()].some((key) => !live.has(key))
  const changed = [...measured].some(
    ([key, height]) => live.has(key) && current.get(key) !== height
  )
  if (!stale && !changed) return current
  const next = new Map<string, number>()
  for (const [key, height] of [...current, ...measured]) {
    if (live.has(key)) next.set(key, height)
  }
  return next
}

function rowAt(offsets: readonly number[], offset: number): number {
  let low = 0
  let high = offsets.length - 1
  while (low < high) {
    const middle = Math.ceil((low + high) / 2)
    if ((offsets[middle] ?? Infinity) <= offset) low = middle
    else high = middle - 1
  }
  return low
}

export function logWindow({
  offsets,
  scrollTop,
  viewport,
  overscan,
}: {
  offsets: readonly number[]
  scrollTop: number
  viewport: number
  overscan: number
}): RowWindow {
  const count = offsets.length - 1
  if (count <= 0) return { start: 0, end: 0, before: 0, after: 0 }
  const clamp = (index: number) => Math.min(Math.max(index, 0), count)
  const start = clamp(rowAt(offsets, scrollTop) - overscan)
  const end = clamp(rowAt(offsets, scrollTop + viewport) + overscan + 1)
  return {
    start,
    end,
    before: offsets[start] ?? 0,
    after: (offsets[count] ?? 0) - (offsets[end] ?? 0),
  }
}
