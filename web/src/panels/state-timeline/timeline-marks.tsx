import { markerSpans } from "@/annotations/markers"

import { resolveColor } from "../colors"
import { cssColorToRgb, readableText, type Rgb } from "../contrast"
import {
  barSpan,
  blendOver,
  segmentSpan,
  showsText,
  textPlacement,
  timelineDisplay,
  type ShowValues,
} from "./timeline-layout"
import { type TimelineModel, type TimelineRow } from "./timeline-model"

const fallbackText = "var(--foreground)"

type TimelineOptions = ReturnType<typeof timelineDisplay>

export type TimelinePlace = {
  from: number
  to: number
  plotWidth: number
  rowSize: number
}

export function textColors(
  model: TimelineModel,
  mode: ShowValues,
  backdrop: Rgb
): ReadonlyMap<string, string> {
  const colors = new Map<string, string>()
  if (mode === "never") return colors
  for (const { segments, opacity } of model.rows) {
    for (const { color } of segments) {
      const key = `${opacity}|${color}`
      if (colors.has(key)) continue
      const rgb = cssColorToRgb(resolveColor(color))
      colors.set(
        key,
        rgb ? readableText(blendOver(rgb, backdrop, opacity)) : fallbackText
      )
    }
  }
  return colors
}

function SegmentText({
  text,
  x,
  y,
  width,
  height,
  align,
  color,
}: {
  text: string
  x: number
  y: number
  width: number
  height: number
  align: TimelineOptions["alignValue"]
  color: string
}) {
  const place = textPlacement(align, width)
  return (
    <svg x={x} y={y} width={width} height={height}>
      <text
        x={place.x}
        y={height / 2}
        textAnchor={place.anchor}
        dominantBaseline="central"
        fontSize={12}
        style={{
          fill: color,
        }}
      >
        {text}
      </text>
    </svg>
  )
}

export function Segments({
  rows,
  options,
  colors,
  cells,
  place: { from, to, plotWidth, rowSize },
}: {
  rows: readonly TimelineRow[]
  options: TimelineOptions
  colors: ReadonlyMap<string, string>
  cells: boolean
  place: TimelinePlace
}) {
  const span = Math.max(1, to - from)
  const bar = barSpan(rowSize, options.rowHeight)
  return rows.map((row, index) =>
    row.segments.map((segment) => {
      const left = ((segment.from - from) / span) * plotWidth
      const length = ((segment.to - segment.from) / span) * plotWidth
      const across = segmentSpan(
        left,
        length,
        cells ? options.columnWidth : undefined,
        cells
      )
      const top = index * rowSize + bar.offset
      return (
        <g key={`${row.key}:${segment.from}`}>
          <rect
            x={across.offset}
            y={top}
            width={across.size}
            height={bar.size}
            rx={2}
            style={{
              fill: segment.color,
              fillOpacity: row.opacity,
              stroke: row.border > 0 ? segment.color : undefined,
              strokeWidth: row.border,
            }}
          />
          {showsText(options.showValues, length, bar.size) ? (
            <SegmentText
              text={segment.text}
              x={across.offset}
              y={top}
              width={across.size}
              height={bar.size}
              align={options.alignValue}
              color={
                colors.get(`${row.opacity}|${segment.color}`) ?? fallbackText
              }
            />
          ) : null}
        </g>
      )
    })
  )
}

export function AnnotationMarks({
  markers,
  height,
}: {
  markers: ReturnType<typeof markerSpans>
  height: number
}) {
  return markers.map(({ annotation, x, x2 }) => (
    <g key={annotation.id} pointerEvents="none">
      {x2 !== null ? (
        <rect
          x={x}
          y={0}
          width={x2 - x}
          height={height}
          fill="var(--threshold-info)"
          fillOpacity={0.1}
        />
      ) : null}
      {[x, ...(x2 === null ? [] : [x2])].map((at) => (
        <line
          key={at}
          x1={Math.round(at) + 0.5}
          x2={Math.round(at) + 0.5}
          y1={0}
          y2={height}
          stroke="var(--threshold-info)"
          strokeWidth={1}
        />
      ))}
    </g>
  ))
}
