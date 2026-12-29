import { thresholdIcons } from "../thresholds"
import type { Tip } from "./geo-model"

const tooltipOffset = 12
const tooltipHeight = 120

export type Hover = { tip: Tip; x: number; y: number }

export function MapTooltip({
  hover,
  width,
  height,
}: {
  hover: Hover
  width: number
  height: number
}) {
  const { tip } = hover
  const onRight = hover.x > width / 2
  const Icon = tip.state ? thresholdIcons[tip.state.level] : null
  return (
    <div
      role="tooltip"
      className="pointer-events-none absolute z-10 max-w-64 min-w-36 rounded-control border border-border bg-popover px-2 py-1.5 text-xs text-popover-foreground"
      style={{
        top: Math.min(
          hover.y + tooltipOffset,
          Math.max(0, height - tooltipHeight)
        ),
        ...(onRight
          ? { right: width - hover.x + tooltipOffset }
          : { left: hover.x + tooltipOffset }),
      }}
    >
      <div className="mb-1 text-muted-foreground tabular-nums">{tip.label}</div>
      {tip.details.map((detail) => (
        <div key={detail.name} className="flex justify-between gap-3">
          <span className="min-w-0 truncate text-muted-foreground">
            {detail.name}
          </span>
          <span className="min-w-0 truncate font-medium tabular-nums">
            {detail.text}
          </span>
        </div>
      ))}
      {Icon && tip.state ? (
        <div className="mt-1 flex items-center gap-1">
          <Icon
            className="size-3 shrink-0"
            strokeWidth={2.4}
            aria-hidden="true"
            style={{ color: tip.color }}
          />
          <span>{tip.state.word}</span>
        </div>
      ) : null}
    </div>
  )
}
