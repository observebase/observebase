import { axisTicks } from "@/lib/axis-ticks"
import { withOccurrenceKeys } from "@/lib/occurrence-keys"
import { timeTicks } from "@/lib/time-ticks"
import { axisFormat } from "@/lib/units"
import { cn } from "@/lib/utils"

import { seriesNames, type MetricsSnapshot } from "./result-model"

const seriesColors = [
  { line: "stroke-series-1", swatch: "bg-series-1" },
  { line: "stroke-series-2", swatch: "bg-series-2" },
  { line: "stroke-series-3", swatch: "bg-series-3" },
  { line: "stroke-series-4", swatch: "bg-series-4" },
] as const

function colorOf(index: number) {
  return seriesColors[index % seriesColors.length] ?? seriesColors[0]
}

const chartWidth = 700
const chartHeight = 120
const valueIntervals = 4
const timeIntervals = 4
const edgePercent = 5

type Point = readonly [number, number]

function pointsOf(series: MetricsSnapshot["series"][number]): Point[] {
  return series.points.flatMap((point): Point[] => {
    const [at, value] = point
    return at === undefined || value === undefined ? [] : [[at, value]]
  })
}

function chartOf(series: MetricsSnapshot["series"]) {
  const lines = series.map(pointsOf)
  const flat = lines.flat()
  if (flat.length === 0) return null
  const times = [...new Set(flat.map(([at]) => at))].sort((a, b) => a - b)
  const values = flat.map(([, value]) => value)
  const lowest = Math.min(0, ...values)
  const highest = Math.max(0, ...values)
  const { min, max, ticks } = axisTicks(
    lowest,
    highest === lowest ? lowest + 1 : highest,
    valueIntervals
  )
  const left = times[0] ?? 0
  const span = Math.max(1, (times.at(-1) ?? left) - left)
  const x = (at: number) => (at - left) / span
  const y = (value: number) => 1 - (value - min) / (max - min)
  const format = axisFormat(ticks, "short")
  return {
    values: ticks.map((tick) => ({ at: y(tick), label: format(tick) })),
    times: timeTicks(times, timeIntervals, undefined)
      .map(({ index, label }) => ({
        percent: x(times[index] ?? left) * 100,
        label,
      }))
      .filter(
        ({ percent }) => percent >= edgePercent && percent <= 100 - edgePercent
      ),
    paths: lines.map((points) =>
      points
        .map(([at, value]) => {
          const [across, down] = [x(at) * chartWidth, y(value) * chartHeight]
          return `${across.toFixed(1)},${down.toFixed(1)}`
        })
        .join(" ")
    ),
  }
}

export function SeriesChart({ series }: { series: MetricsSnapshot["series"] }) {
  const chart = chartOf(series)
  if (chart === null) return null
  const names = seriesNames(series)
  const lines = withOccurrenceKeys(names, (name) => name).map(
    ({ key, item: name }, index) => ({
      key,
      name,
      points: chart.paths[index],
      color: colorOf(index),
    })
  )
  return (
    <div className="px-3 pt-1 pb-2.5">
      <div className="flex gap-2 text-11 text-muted-foreground tabular-nums">
        <div className="flex h-[136px] flex-none flex-col-reverse justify-between text-right leading-4">
          {chart.values.map(({ label }) => (
            <span key={label}>{label}</span>
          ))}
        </div>
        <div className="min-w-0 flex-1 pt-2">
          <svg
            role="img"
            aria-label={names.join(", ")}
            viewBox={`0 0 ${chartWidth} ${chartHeight}`}
            preserveAspectRatio="none"
            className="block h-[120px] w-full overflow-visible"
          >
            {chart.values.map(({ at }) => (
              <line
                key={at}
                x1={0}
                x2={chartWidth}
                y1={at * chartHeight}
                y2={at * chartHeight}
                strokeWidth={1}
                vectorEffect="non-scaling-stroke"
                className="stroke-border"
              />
            ))}
            {lines.map(({ key, points, color }) => (
              <polyline
                key={key}
                points={points}
                fill="none"
                strokeWidth={1.6}
                strokeLinejoin="round"
                vectorEffect="non-scaling-stroke"
                className={color.line}
              />
            ))}
          </svg>
          <div className="relative mt-1.5 h-4 leading-4">
            {chart.times.map(({ percent, label }) => (
              <span
                key={percent}
                style={{ left: `${percent}%` }}
                className="absolute -translate-x-1/2 whitespace-nowrap"
              >
                {label}
              </span>
            ))}
          </div>
        </div>
      </div>
      {series.length > 1 ? (
        <ul className="m-0 mt-1.5 flex list-none flex-wrap gap-x-3 gap-y-1 p-0 text-xs text-muted-foreground">
          {lines.map(({ key, name, color }) => (
            <li key={key} className="flex items-center gap-1.5">
              <span
                aria-hidden="true"
                className={cn("h-0.5 w-3 rounded-full", color.swatch)}
              />
              {name}
            </li>
          ))}
        </ul>
      ) : null}
    </div>
  )
}
