import { memo, type CSSProperties } from "react"

import { areaOpacity } from "../timeseries/threshold-style"
import { scalePosition } from "../value-axis"
import {
  barRect,
  categoryBand,
  roundedBarPath,
  type BarOptions,
  type BarchartModel,
  type Hit,
  type Layout,
  type ThresholdMarks,
} from "./barchart-model"

function valuePosition(layout: Layout, value: number): number {
  const share = scalePosition(value, layout.min, layout.max, layout.scale)
  return layout.orientation === "vertical"
    ? layout.plot.height - share * layout.plot.height
    : share * layout.plot.width
}

function lineAcross({ orientation, plot }: Layout, at: number) {
  return orientation === "vertical"
    ? { x1: 0, x2: plot.width, y1: at, y2: at }
    : { x1: at, x2: at, y1: 0, y2: plot.height }
}

function bandAcross(layout: Layout, from: number, to: number) {
  const { width, height } = layout.plot
  const start = valuePosition(layout, from)
  const end = valuePosition(layout, to)
  return layout.orientation === "vertical"
    ? { x: 0, y: end, width, height: start - end }
    : { x: start, y: 0, width: end - start, height }
}

function AxisBorder({
  model,
  layout,
}: {
  model: BarchartModel
  layout: Layout
}) {
  const { settings, color } = model.axis
  if (!settings.border || settings.side === "hidden") return null
  const atEnd = settings.side === "end"
  const { width, height } = layout.plot
  const at =
    layout.orientation === "vertical"
      ? { x1: atEnd ? width : 0, x2: atEnd ? width : 0, y1: 0, y2: height }
      : { x1: 0, x2: width, y1: atEnd ? 0 : height, y2: atEnd ? 0 : height }
  return (
    <line
      data-part="axis-border"
      {...at}
      style={{ stroke: color ?? "var(--muted-foreground)", strokeWidth: 1 }}
    />
  )
}

type BarSeries = BarchartModel["series"][number]
type BarValue = BarchartModel["bars"][number][number]

function Bar({
  bar,
  series,
  category,
  layout,
  outlined,
  radius,
}: {
  bar: BarValue
  series: BarSeries
  category: number
  layout: Layout
  outlined: boolean
  radius: number
}) {
  const rect = barRect(layout, category, series.slot, bar)
  const path = bar.roundEnd
    ? roundedBarPath(rect, layout.orientation, bar.end < bar.start, radius)
    : null
  const border = series.borderWidth > 0 ? bar.color : "none"
  const style: CSSProperties = {
    fill: bar.color,
    fillOpacity: series.fillOpacity,
    stroke: outlined ? "var(--foreground)" : border,
    strokeWidth: outlined ? 1 : series.borderWidth,
  }
  return path ? (
    <path data-series={series.key} d={path} style={style} />
  ) : (
    <rect data-series={series.key} {...rect} style={style} />
  )
}

export const Bars = memo(function Bars({
  model,
  layout,
  ticks,
  marks,
  hovered,
  options,
}: {
  model: BarchartModel
  layout: Layout
  ticks: number[]
  marks: ThresholdMarks | null
  hovered: Hit | null
  options: Pick<BarOptions, "barRadius" | "fullHighlight">
}) {
  const band =
    options.fullHighlight && hovered
      ? categoryBand(layout, hovered.category)
      : null
  const gridTicks = model.axis.settings.grid
    ? ticks.filter((tick) => tick !== 0)
    : []
  return (
    <>
      {gridTicks.map((tick) => (
        <line
          key={tick}
          {...lineAcross(layout, valuePosition(layout, tick))}
          style={{ stroke: "var(--border)", strokeWidth: 1 }}
        />
      ))}
      {marks?.bands.map(({ from, to, color }) => (
        <rect
          key={`${from}:${to}`}
          data-part="threshold-band"
          {...bandAcross(layout, from, to)}
          style={{ fill: color, opacity: areaOpacity }}
        />
      ))}
      {band ? (
        <rect
          data-part="highlight"
          {...band}
          style={{ fill: "var(--foreground)", opacity: 0.06 }}
        />
      ) : null}
      {model.bars.map((row, category) =>
        row.map((bar, index) => {
          const series = model.series[index]
          if (bar.value === null || series === undefined) return null
          return (
            <Bar
              key={`${category}:${series.key}`}
              bar={bar}
              series={series}
              category={category}
              layout={layout}
              outlined={
                !options.fullHighlight &&
                hovered?.category === category &&
                hovered.bar === index
              }
              radius={options.barRadius}
            />
          )
        })
      )}
      {marks?.lines.map(({ at, color }) => (
        <line
          key={at}
          data-part="threshold-line"
          {...lineAcross(layout, valuePosition(layout, at))}
          style={{
            stroke: color,
            strokeWidth: 1,
            strokeDasharray: marks.dashed ? "4 4" : undefined,
          }}
        />
      ))}
      {layout.scale.kind === "log" ? null : (
        <line
          data-part="baseline"
          {...lineAcross(layout, valuePosition(layout, 0))}
          style={{ stroke: "var(--border)", strokeWidth: 1 }}
        />
      )}
      <AxisBorder model={model} layout={layout} />
    </>
  )
})
