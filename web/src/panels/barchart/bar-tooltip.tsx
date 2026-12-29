import type { BarOptions, BarchartModel, Hit } from "./barchart-model"
import type { Size } from "./plot-room"

const tooltipOffset = 12

export type Pointer = Hit & { x: number; y: number }

export function BarTooltip({
  model,
  pointer,
  indexes,
  plot,
  options,
}: {
  model: BarchartModel
  pointer: Pointer
  indexes: number[]
  plot: Size
  options: Pick<BarOptions, "tooltipMaxWidth" | "tooltipMaxHeight">
}) {
  const row = model.bars[pointer.category] ?? []
  const onRight = pointer.x > plot.width / 2
  return (
    <div
      role="tooltip"
      className="pointer-events-none absolute z-10 min-w-36 overflow-hidden rounded-control border border-border bg-popover px-2 py-1.5 text-xs text-popover-foreground"
      style={{
        top: Math.max(0, pointer.y - tooltipOffset),
        maxWidth: options.tooltipMaxWidth,
        maxHeight: options.tooltipMaxHeight,
        ...(onRight
          ? { right: plot.width - pointer.x + tooltipOffset }
          : { left: pointer.x + tooltipOffset }),
      }}
    >
      <div className="mb-1 text-muted-foreground">
        {model.categories[pointer.category]?.title}
      </div>
      {indexes.map((index) => {
        const series = model.series[index]
        const bar = row[index]
        if (series === undefined || bar === undefined) return null
        return (
          <div key={series.key} className="flex items-center gap-1.5">
            <span
              aria-hidden="true"
              className="size-2 shrink-0"
              style={{ backgroundColor: bar.color }}
            />
            <span className="min-w-0 flex-1 truncate">{series.name}</span>
            <span className="pl-3 tabular-nums">{bar.shown.text}</span>
          </div>
        )
      })}
    </div>
  )
}
