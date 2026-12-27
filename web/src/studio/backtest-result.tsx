import type { TriggerBacktest } from "./triggers"
import { Muted } from "./section"
import { usdText } from "./state"

const chartWidth = 600
const chartHeight = 64
const margin = 4

function spanText(result: Pick<TriggerBacktest, "from" | "to">): string {
  const hours = Math.round(
    (Date.parse(result.to) - Date.parse(result.from)) / 3_600_000
  )
  if (!Number.isFinite(hours) || hours <= 0) return "the replayed window"
  if (hours < 48) return `${hours} ${hours === 1 ? "hour" : "hours"}`
  return `${Math.round(hours / 24)} days`
}

function windowText(result: Pick<TriggerBacktest, "from" | "to">): string {
  const span = spanText(result)
  return span === "the replayed window" ? span : `the last ${span}`
}

export function backtestSummary(result: TriggerBacktest): string {
  const wakes = `${result.would_wake} ${result.would_wake === 1 ? "wake" : "wakes"} in ${spanText(result)}`
  if (result.would_wake === 0) return wakes
  if (result.estimated_spend_usd !== null) {
    return `${wakes} · about ${usdText(result.estimated_spend_usd)}`
  }
  return result.upper_bound_spend_usd === null
    ? wakes
    : `${wakes} · up to ${usdText(result.upper_bound_spend_usd)}`
}

export function BacktestChart({
  result,
  className = "block h-16 w-full",
}: {
  result: TriggerBacktest
  className?: string
}) {
  const { series, threshold } = result
  if (series.length < 2) return null
  const values = series.map((point) => point.value)
  const low = Math.min(0, ...values, threshold ?? 0)
  const high = Math.max(...values, threshold ?? 0)
  const span = high - low === 0 ? 1 : high - low
  const y = (value: number) =>
    chartHeight - margin - ((value - low) / span) * (chartHeight - 2 * margin)
  const line = series
    .map(
      (point, index) =>
        `${((index / (series.length - 1)) * chartWidth).toFixed(1)},${y(point.value).toFixed(1)}`
    )
    .join(" ")
  return (
    <svg
      role="img"
      aria-label={`The signal over ${windowText(result)}, with the threshold line`}
      viewBox={`0 0 ${chartWidth} ${chartHeight}`}
      preserveAspectRatio="none"
      className={className}
    >
      {[0.1, 0.4, 0.7, 1].map((fraction) => (
        <line
          key={fraction}
          x1={0}
          x2={chartWidth}
          y1={margin + fraction * (chartHeight - 2 * margin)}
          y2={margin + fraction * (chartHeight - 2 * margin)}
          strokeWidth={1}
          vectorEffect="non-scaling-stroke"
          className="stroke-chart-grid"
        />
      ))}
      {threshold === null ? null : (
        <line
          x1={0}
          x2={chartWidth}
          y1={y(threshold)}
          y2={y(threshold)}
          strokeWidth={1}
          strokeDasharray="4 3"
          vectorEffect="non-scaling-stroke"
          className="stroke-status-critical"
        />
      )}
      <polyline
        points={line}
        fill="none"
        strokeWidth={1.5}
        strokeLinejoin="round"
        vectorEffect="non-scaling-stroke"
        className="stroke-series-1"
      />
    </svg>
  )
}

export function BacktestNotes({ result }: { result: TriggerBacktest }) {
  return (
    <>
      {result.no_data ? <Muted>No span metrics</Muted> : null}
      {result.truncated ? <Muted>Lower bound</Muted> : null}
    </>
  )
}
