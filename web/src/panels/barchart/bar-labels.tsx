import type { CSSProperties } from "react"

import { cn } from "@/lib/utils"

import { scalePosition } from "../value-axis"
import {
  barRect,
  categoryLabelFit,
  labelSpot,
  lineHeightFor,
  textWidthFor,
  truncateLabel,
  type BarOptions,
  type BarchartModel,
  type LabelSpot,
  type Layout,
  type Rect,
  type showValuesOf,
} from "./barchart-model"
import {
  axisLabelThickness,
  maxRotatedLabelWidth,
  padRight,
  rotatedPad,
  textWidth,
  type Size,
} from "./plot-room"

const edgeGap = 4

function valueLabelStyle(
  rect: Rect,
  orientation: Layout["orientation"],
  plot: Size,
  spot: Exclude<LabelSpot, null>,
  negative: boolean,
  lineHeight: number
): CSSProperties {
  const inside = spot === "inside"
  if (orientation === "vertical") {
    const top = inside
      ? negative
        ? rect.y + rect.height - lineHeight - 2
        : rect.y + 2
      : negative
        ? rect.y + rect.height
        : rect.y - lineHeight
    return { left: rect.x + rect.width / 2, top, transform: "translateX(-50%)" }
  }
  const top = rect.y + rect.height / 2
  const transform = "translateY(-50%)"
  if (inside) {
    return negative
      ? { left: rect.x + 4, top, transform }
      : { right: plot.width - (rect.x + rect.width) + 4, top, transform }
  }
  return negative
    ? { right: plot.width - rect.x + 4, top, transform }
    : { left: rect.x + rect.width + 4, top, transform }
}

export function ValueLabels({
  model,
  layout,
  mode,
  textColors,
  fontSize,
}: {
  model: BarchartModel
  layout: Layout
  mode: ReturnType<typeof showValuesOf>
  textColors: Map<string, string | undefined>
  fontSize: number
}) {
  if (mode === "never") return null
  const lineHeight = lineHeightFor(fontSize)
  return (
    <>
      {model.bars.map((row, category) =>
        row.map((bar, index) => {
          const series = model.series[index]
          if (bar.value === null || series === undefined) return null
          const rect = barRect(layout, category, series.slot, bar)
          const negative = bar.end < bar.start
          const spot = labelSpot(
            mode,
            rect,
            layout.orientation,
            layout.plot,
            textWidthFor(bar.shown.text, fontSize),
            { stacked: series.stack !== "none", negative, lineHeight }
          )
          if (spot === null) return null
          return (
            <span
              key={`${category}:${series.key}`}
              aria-hidden="true"
              className="pointer-events-none absolute whitespace-nowrap tabular-nums"
              style={{
                fontSize,
                lineHeight: `${lineHeight}px`,
                ...valueLabelStyle(
                  rect,
                  layout.orientation,
                  layout.plot,
                  spot,
                  negative,
                  lineHeight
                ),
                color:
                  spot === "inside" ? textColors.get(bar.color) : undefined,
              }}
            >
              {bar.shown.text}
            </span>
          )
        })
      )}
    </>
  )
}

export function CategoryLabels({
  model,
  layout,
  labelWidth,
  gutter,
  rotation,
  options,
}: {
  model: BarchartModel
  layout: Layout
  labelWidth: number
  gutter: number
  rotation: number
  options: Pick<BarOptions, "xTickRotation" | "xTickSpacing" | "xTickMaxLength">
}) {
  const vertical = layout.orientation === "vertical"
  const across = vertical ? layout.plot.width : layout.plot.height
  const slot = across / layout.count
  const labels = model.categories.map((category) =>
    truncateLabel(category.label, options.xTickMaxLength)
  )
  const { step, lineHeight } = categoryLabelFit(
    vertical,
    layout.count,
    across,
    Math.max(0, ...labels.map(textWidth)),
    rotation,
    options
  )
  return (
    <>
      {model.categories.map((category, index) => {
        if (index % step !== 0) return null
        const center = index * slot + slot / 2
        const text = labels[index]
        if (rotation !== 0) {
          const toRight = rotation > 0
          return (
            <span
              key={category.key}
              title={category.title}
              aria-hidden="true"
              className="absolute truncate text-xs leading-4 whitespace-nowrap text-muted-foreground"
              style={{
                maxWidth: maxRotatedLabelWidth,
                left: center,
                top: layout.plot.height + rotatedPad,
                transformOrigin: toRight ? "right top" : "left top",
                transform: `translateX(${toRight ? "-100%" : "0"}) rotate(${-rotation}deg)`,
              }}
            >
              {text}
            </span>
          )
        }
        const half = Math.min(
          (slot * step) / 2,
          center + gutter - edgeGap,
          layout.plot.width - center + padRight - edgeGap
        )
        return (
          <span
            key={category.key}
            title={category.title}
            aria-hidden="true"
            className={cn(
              "absolute truncate text-xs leading-4 text-muted-foreground",
              vertical ? "top-full mt-2 text-center" : "pr-2 text-right"
            )}
            style={
              vertical
                ? {
                    left: center - half + edgeGap / 2,
                    width: half * 2 - edgeGap,
                  }
                : {
                    left: -labelWidth,
                    width: labelWidth,
                    top: center - lineHeight / 2,
                    lineHeight: `${lineHeight}px`,
                  }
            }
          >
            {text}
          </span>
        )
      })}
    </>
  )
}

export function ValueAxis({
  model,
  layout,
  labels,
  extent,
}: {
  model: BarchartModel
  layout: Layout
  labels: { tick: number; text: string }[]
  extent: number
}) {
  const { settings, color } = model.axis
  if (settings.side === "hidden") return null
  const vertical = layout.orientation === "vertical"
  const atEnd = settings.side === "end"
  const { width, height } = layout.plot
  const tone = color ? { color } : undefined
  return (
    <>
      {labels.map(({ tick, text }) => {
        const share = scalePosition(tick, layout.min, layout.max, layout.scale)
        return (
          <span
            key={tick}
            aria-hidden="true"
            className={cn(
              "absolute text-xs leading-4 whitespace-nowrap tabular-nums",
              color ? undefined : "text-muted-foreground",
              vertical
                ? atEnd
                  ? "left-full pl-2"
                  : "right-full pr-2"
                : atEnd
                  ? "bottom-full pb-2"
                  : "top-full pt-2"
            )}
            style={{
              ...tone,
              ...(vertical
                ? {
                    top: height - share * height,
                    transform: "translateY(-50%)",
                  }
                : { left: share * width, transform: "translateX(-50%)" }),
            }}
          >
            {text}
          </span>
        )
      })}
      {settings.label ? (
        <span
          data-part="axis-label"
          aria-hidden="true"
          className="absolute text-center text-xs leading-[18px] whitespace-nowrap text-muted-foreground"
          style={
            vertical
              ? {
                  writingMode: "vertical-rl",
                  transform: atEnd ? undefined : "rotate(180deg)",
                  top: 0,
                  height,
                  ...(atEnd
                    ? { left: width + extent - axisLabelThickness }
                    : { left: -extent }),
                }
              : {
                  left: 0,
                  width,
                  ...(atEnd
                    ? { top: -extent }
                    : { top: height + extent - axisLabelThickness }),
                }
          }
        >
          {settings.label}
        </span>
      ) : null}
    </>
  )
}
