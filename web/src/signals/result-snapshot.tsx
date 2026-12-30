import { Badge } from "@/components/ui/badge"
import { withOccurrenceKeys } from "@/lib/occurrence-keys"
import { cn } from "@/lib/utils"

import {
  durationText,
  isLogs,
  isMetrics,
  isTraces,
  patternShare,
  type LogsSnapshot,
  type RunResult,
  type TracesSnapshot,
} from "./result-model"
import { SeriesChart } from "./series-chart"

const lineClock = new Intl.DateTimeFormat("en-GB", {
  hour: "2-digit",
  minute: "2-digit",
  second: "2-digit",
  fractionalSecondDigits: 3,
  hour12: false,
})

function lineTime(iso: string): string {
  const at = new Date(iso)
  return Number.isNaN(at.getTime()) ? iso : lineClock.format(at)
}

const histogramWidth = 700
const histogramHeight = 44

function Histogram({ buckets }: { buckets: LogsSnapshot["histogram"] }) {
  if (buckets.length === 0) return null
  const top = Math.max(1, ...buckets.map((bucket) => bucket.count))
  const slot = histogramWidth / buckets.length
  return (
    <div className="px-3 pt-1 pb-2">
      <svg
        role="img"
        aria-label="Lines over time"
        viewBox={`0 0 ${histogramWidth} ${histogramHeight}`}
        preserveAspectRatio="none"
        className="block h-11 w-full"
      >
        {buckets.map((bucket, index) => {
          const height = Math.max(1.5, (bucket.count / top) * histogramHeight)
          return (
            <rect
              key={bucket.at}
              x={index * slot + 1}
              y={histogramHeight - height}
              width={Math.max(1, slot - 2)}
              height={height}
              rx={1.5}
              className="fill-series-1 opacity-85"
            />
          )
        })}
      </svg>
    </div>
  )
}

function PatternRows({ patterns }: { patterns: LogsSnapshot["patterns"] }) {
  const top = Math.max(0, ...patterns.map((pattern) => pattern.count))
  return (
    <ul className="m-0 flex list-none flex-col p-0">
      {patterns.map((pattern) => (
        <li
          key={pattern.pattern}
          className="flex items-center gap-2.5 px-3 py-1.5 text-13"
        >
          <code className="min-w-0 flex-1 truncate font-mono text-xs">
            {pattern.pattern}
          </code>
          {pattern.new ? (
            <Badge variant="accent" className="h-5 text-11">
              new
            </Badge>
          ) : null}
          <span
            aria-hidden="true"
            className="h-1.5 w-[90px] flex-none overflow-hidden rounded-chip bg-muted @max-[560px]/result:hidden"
          >
            <span
              className="block h-full bg-series-1"
              style={{ width: `${patternShare(pattern.count, top)}%` }}
            />
          </span>
          <span className="w-11 flex-none text-right text-xs text-muted-foreground tabular-nums">
            {pattern.count.toLocaleString("en")}
          </span>
        </li>
      ))}
    </ul>
  )
}

function LineRows({ lines }: { lines: LogsSnapshot["lines"] }) {
  return (
    <ul className="m-0 flex list-none flex-col p-0">
      {withOccurrenceKeys(lines, (line) => line.at).map(
        ({ key, item: line }) => (
          <li
            key={key}
            className="flex items-center gap-2.5 px-3 py-[5px] font-mono text-xs @max-[560px]/result:nth-[n+4]:hidden"
          >
            <span className="flex-none text-muted-foreground">
              {lineTime(line.at)}
            </span>
            <span className="min-w-0 flex-1 truncate">{line.text}</span>
          </li>
        )
      )}
    </ul>
  )
}

function LogsView({ snapshot }: { snapshot: LogsSnapshot }) {
  return (
    <>
      <Histogram buckets={snapshot.histogram} />
      <PatternRows patterns={snapshot.patterns} />
      <LineRows lines={snapshot.lines} />
    </>
  )
}

function TraceRows({ traces }: { traces: TracesSnapshot["traces"] }) {
  const slowest = Math.max(1, ...traces.map((trace) => trace.duration_ms))
  return (
    <ul className="m-0 flex list-none flex-col p-0">
      {traces.map((trace) => (
        <li
          key={trace.id}
          className="flex items-center gap-2.5 px-3 py-1.5 text-13 @max-[560px]/result:nth-[n+6]:hidden"
        >
          <code className="w-16 flex-none font-mono text-xs text-muted-foreground">
            {trace.id.slice(0, 6)}
          </code>
          <span className="w-[190px] flex-none truncate @max-[560px]/result:w-auto @max-[560px]/result:min-w-0 @max-[560px]/result:flex-1">
            {trace.root_span}
          </span>
          <span
            aria-hidden="true"
            className="h-2 flex-1 overflow-hidden rounded-chip bg-muted @max-[560px]/result:hidden"
          >
            <span
              className={cn(
                "block h-full",
                trace.error ? "bg-status-critical" : "bg-series-1"
              )}
              style={{
                width: `${Math.max(2, Math.round((trace.duration_ms / slowest) * 100))}%`,
              }}
            />
          </span>
          {trace.error ? (
            <span className="sr-only text-xs text-status-critical @max-[560px]/result:not-sr-only @max-[560px]/result:flex-none">
              Failed
            </span>
          ) : null}
          <span className="w-[60px] flex-none text-right font-mono text-xs whitespace-nowrap">
            {durationText(trace.duration_ms)}
          </span>
          <span className="w-[60px] flex-none text-right text-xs text-muted-foreground">
            {trace.spans} spans
          </span>
        </li>
      ))}
    </ul>
  )
}

export function ResultSnapshot({ result }: { result: RunResult }) {
  const { snapshot } = result
  if (isLogs(snapshot)) return <LogsView snapshot={snapshot} />
  if (isTraces(snapshot)) return <TraceRows traces={snapshot.traces} />
  if (isMetrics(snapshot)) return <SeriesChart series={snapshot.series} />
  return null
}
