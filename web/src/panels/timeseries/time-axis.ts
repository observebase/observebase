import { timeLabel } from "@/lib/time-ticks"

const labelCharWidth = 7
const labelGap = 12
export const minTickSpace = 50

export function timeLabels(
  splits: (number | null)[],
  spanSeconds: number,
  zone: string | undefined
): string[] {
  const spanMs = spanSeconds * 1000
  return splits.map((seconds) =>
    seconds === null ? "" : timeLabel(seconds * 1000, spanMs, zone)
  )
}

export function timeTickSpace(
  atSeconds: number,
  spanSeconds: number,
  zone: string | undefined
): number {
  const label = timeLabel(atSeconds * 1000, spanSeconds * 1000, zone)
  return Math.max(minTickSpace, label.length * labelCharWidth + labelGap)
}
