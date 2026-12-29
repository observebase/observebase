import { zonedDateTime } from "@/lib/time"
import { formatValue } from "@/lib/units"
import { cn } from "@/lib/utils"

import type { Segment } from "./timeline-model"
import type { TooltipEntry } from "./timeline-tooltip"

const tooltipOffset = 12
const singleTooltipHeight = 88
const listTooltipChrome = 40
const listTooltipRow = 18

function Swatch({ color }: { color: string }) {
  return (
    <span
      aria-hidden="true"
      className="size-2.5 shrink-0 rounded-[2px]"
      style={{ backgroundColor: color }}
    />
  )
}

export function TimelineTooltip({
  segment,
  name,
  entries,
  at,
  zone,
  hovered,
  x,
  y,
  width,
  height,
  maxWidth,
  maxHeight,
}: {
  segment: Segment | null
  name: string
  entries: TooltipEntry[] | null
  at: number
  zone: string | undefined
  hovered: number
  x: number
  y: number
  width: number
  height: number
  maxWidth?: number | undefined
  maxHeight?: number | undefined
}) {
  const onRight = x > width / 2
  const estimate = entries
    ? listTooltipChrome + listTooltipRow * entries.length
    : singleTooltipHeight
  return (
    <div
      role="tooltip"
      className="pointer-events-none absolute z-10 min-w-40 overflow-hidden rounded-control border border-border bg-popover px-2 py-1.5 text-xs text-popover-foreground"
      style={{
        top: Math.min(y + tooltipOffset, Math.max(0, height - estimate)),
        maxWidth,
        maxHeight,
        ...(onRight
          ? { right: width - x + tooltipOffset }
          : { left: x + tooltipOffset }),
      }}
    >
      {entries ? (
        <>
          <div className="mb-1 text-muted-foreground tabular-nums">
            {zonedDateTime(at, zone)}
          </div>
          {entries.map((entry) => (
            <div
              key={entry.row}
              className={cn(
                "flex items-center gap-1.5",
                entry.row === hovered && "font-medium"
              )}
            >
              <Swatch color={entry.segment.color} />
              <span className="min-w-0 truncate text-muted-foreground">
                {entry.name}
              </span>
              <span className="ml-auto pl-2">{entry.segment.text}</span>
            </div>
          ))}
        </>
      ) : segment ? (
        <>
          <div className="mb-1 truncate text-muted-foreground">{name}</div>
          <div className="flex items-center gap-1.5 font-medium">
            <Swatch color={segment.color} />
            <span className="min-w-0 truncate">{segment.text}</span>
          </div>
          <div className="mt-1 text-muted-foreground tabular-nums">
            {zonedDateTime(segment.from, zone)} to{" "}
            {zonedDateTime(segment.to, zone)}
          </div>
          <div className="tabular-nums">
            {formatValue(segment.to - segment.from, "dtdurationms")}
          </div>
        </>
      ) : null}
    </div>
  )
}
