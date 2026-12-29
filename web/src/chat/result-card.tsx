import { panelTitle, type Panel } from "@/spec"

export const thumbnailColumns = 4

const sparklineColors = [
  "stroke-series-1",
  "stroke-series-1",
  "stroke-series-2",
  "stroke-series-3",
]

function sparkline(seed: number, dips: boolean): string {
  return Array.from({ length: 21 }, (_, i) => {
    const wave = Math.sin(i * 0.8 + seed) * 4
    const dip = dips && i > 13 && i < 17 ? -8 : 0
    return `${i * 5},${Math.round(14 + wave + dip)}`
  }).join(" ")
}

export function thumbnailSpan(panel: Panel): number {
  return Math.min(
    thumbnailColumns,
    Math.max(1, Math.round(panel.gridPos.w / 6))
  )
}

export function Thumbnail({ panel, index }: { panel: Panel; index: number }) {
  return (
    <div
      style={{ gridColumn: `span ${thumbnailSpan(panel)}` }}
      className="flex h-[52px] min-w-0 flex-col justify-between rounded-[5px] border p-1.5"
    >
      <span className="truncate text-xs text-muted-foreground">
        {panelTitle(panel)}
      </span>
      <svg
        viewBox="0 0 100 24"
        preserveAspectRatio="none"
        className="h-[22px] w-full"
      >
        <polyline
          points={sparkline(index + 1, index % 2 === 1)}
          fill="none"
          strokeWidth={1.5}
          vectorEffect="non-scaling-stroke"
          className={sparklineColors[index % sparklineColors.length]}
        />
      </svg>
    </div>
  )
}
