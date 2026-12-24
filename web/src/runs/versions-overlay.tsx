import {
  evidencePanels,
  useAnswerPanelData,
  type Answer,
} from "@/answers/queries"
import { Badge } from "@/components/ui/badge"
import { isDataPanel } from "@/spec"

import { evidenceItems } from "./claims-model"

import {
  clockRange,
  niceCeiling,
  overlayPoints,
  sharedRead,
  type OverlayPoint,
  type SharedRead,
} from "./versions"

const width = 600
const height = 120

type Side = { finding: Answer; name: string }

function pathOf(points: readonly OverlayPoint[], span: number, top: number) {
  return points
    .map((point, index) => {
      const x = (point.offset / span) * width
      const y = height - (point.value / top) * height
      return `${index === 0 ? "M" : "L"}${x.toFixed(1)},${y.toFixed(1)}`
    })
    .join(" ")
}

const numberText = new Intl.NumberFormat(undefined, {
  maximumFractionDigits: 2,
  notation: "compact",
})

const timeText = (zone: string | undefined) =>
  new Intl.DateTimeFormat("en-GB", {
    timeZone: zone,
    hour: "2-digit",
    minute: "2-digit",
    hourCycle: "h23",
  })

function Chart({
  title,
  start,
  zone,
  left,
  right,
}: {
  title: string
  start: number
  zone: string | undefined
  left: { name: string; points: OverlayPoint[] }
  right: { name: string; points: OverlayPoint[] }
}) {
  const all = [...left.points, ...right.points]
  const span = Math.max(1, ...all.map((point) => point.offset))
  const top = niceCeiling(Math.max(0, ...all.map((point) => point.value)))
  const ticks = [top, top / 2, 0]
  const marks = [0, 0.25, 0.5, 0.75]
  const clock = timeText(zone)
  return (
    <div className="flex flex-col gap-1.5">
      <div className="flex gap-2">
        <div
          aria-hidden="true"
          className="flex h-[120px] flex-col justify-between py-0 text-right font-mono text-11 leading-none text-muted-foreground"
        >
          {ticks.map((tick) => (
            <span key={tick}>{numberText.format(tick)}</span>
          ))}
        </div>
        <div className="min-w-0 flex-1">
          <svg
            role="img"
            aria-label={title}
            viewBox={`0 0 ${width} ${height}`}
            preserveAspectRatio="none"
            className="block h-[120px] w-full overflow-visible"
          >
            {ticks.map((tick) => (
              <line
                key={tick}
                x1={0}
                x2={width}
                y1={height - (tick / top) * height}
                y2={height - (tick / top) * height}
                strokeWidth={1}
                vectorEffect="non-scaling-stroke"
                className="stroke-chart-grid"
              />
            ))}
            <path
              d={pathOf(right.points, span, top)}
              fill="none"
              strokeWidth={1.6}
              strokeDasharray="3 3"
              strokeLinejoin="round"
              vectorEffect="non-scaling-stroke"
              className="stroke-series-7"
            />
            <path
              d={pathOf(left.points, span, top)}
              fill="none"
              strokeWidth={1.6}
              strokeLinejoin="round"
              vectorEffect="non-scaling-stroke"
              className="stroke-series-1"
            />
          </svg>
          <div
            aria-hidden="true"
            className="relative h-4 font-mono text-11 text-muted-foreground"
          >
            {marks.map((mark) => (
              <span
                key={mark}
                className="absolute top-1 leading-none"
                style={{ left: `${mark * 100}%` }}
              >
                {clock.format(new Date(start + mark * span))}
              </span>
            ))}
          </div>
        </div>
      </div>
      <ul
        aria-label="Legend"
        className="flex flex-wrap gap-x-3 font-mono text-xs text-muted-foreground"
      >
        <li className="flex items-center gap-1.5">
          <span aria-hidden="true" className="h-0.5 w-3 bg-series-1" />
          {left.name}
        </li>
        <li className="flex items-center gap-1.5">
          <span
            aria-hidden="true"
            className="w-3 border-t-2 border-dashed border-series-7"
          />
          {right.name}
        </li>
      </ul>
    </div>
  )
}

export function VersionsOverlay({
  left,
  right,
  zone,
}: {
  left: Side
  right: Side
  zone: string | undefined
}) {
  const read = sharedRead(
    evidencePanels(left.finding),
    evidencePanels(right.finding)
  )
  if (read === null) return null
  return <Overlay read={read} left={left} right={right} zone={zone} />
}

function Overlay({
  read,
  left,
  right,
  zone,
}: {
  read: SharedRead
  left: Side
  right: Side
  zone: string | undefined
}) {
  const leftData = useAnswerPanelData({
    answerId: left.finding.id,
    panel: read.left,
    enabled: true,
  })
  const rightData = useAnswerPanelData({
    answerId: right.finding.id,
    panel: read.right,
    enabled: true,
  })
  const item = evidenceItems(left.finding).find(
    (entry) => entry.id === read.left.id
  )
  const title = `${read.left.title}, ${left.name} against ${right.name}`
  const leftPoints =
    leftData.data === undefined ? null : overlayPoints(leftData.data)
  const rightPoints =
    rightData.data === undefined ? null : overlayPoints(rightData.data)
  if (leftData.isError || rightData.isError) return null
  if (leftData.data !== undefined && leftPoints === null) return null
  if (rightData.data !== undefined && rightPoints === null) return null
  const datasource = isDataPanel(read.left) ? read.left.datasource : undefined
  return (
    <figure
      aria-label={title}
      className="flex flex-col gap-2 rounded-card bg-canvas px-3.5 py-3"
    >
      <figcaption className="flex flex-wrap items-baseline gap-x-2 text-13">
        {item === undefined ? null : (
          <Badge variant="outline" className="bg-background font-mono">
            {item.label}
          </Badge>
        )}
        <span className="min-w-0 font-medium wrap-anywhere">{title}</span>
        {item === undefined ? null : (
          <span className="ml-auto font-mono text-xs text-muted-foreground">
            {datasource === undefined ? "" : `${datasource} · `}
            {clockRange(item.from, item.to, zone)}
          </span>
        )}
      </figcaption>
      {leftData.data === undefined ||
      leftPoints === null ||
      rightPoints === null ? (
        <div aria-busy="true" className="h-[150px]" />
      ) : (
        <Chart
          title={title}
          start={Date.parse(leftData.data.meta.from)}
          zone={zone}
          left={{ name: left.name, points: leftPoints }}
          right={{ name: right.name, points: rightPoints }}
        />
      )}
    </figure>
  )
}
