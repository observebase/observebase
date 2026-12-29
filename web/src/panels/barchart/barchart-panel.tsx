import {
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type MouseEvent,
} from "react"

import { useElementSize } from "@/lib/use-element-size"
import { axisFormat } from "@/lib/units"
import { useTheme } from "@/lib/theme"
import { cn } from "@/lib/utils"

import { rectWithin, surfaceOf, useAnchorPublisher } from "../anchor-layout"
import { resolveColor } from "../colors"
import { cssColorToRgb, readableText } from "../contrast"
import { useSeriesLegend } from "../legend/use-series-legend"
import type { PanelRenderer } from "../types"
import { CategoryLabels, ValueAxis, ValueLabels } from "./bar-labels"
import { BarTooltip, type Pointer } from "./bar-tooltip"
import {
  barOptions,
  barSource,
  barchartModel,
  hitTest,
  legendEntries,
  shareOf,
  showValuesOf,
  thresholdMarks,
  tooltipIndexes,
  truncateLabel,
  type BarOptions,
  type BarchartModel,
  type Layout,
} from "./barchart-model"
import { Bars } from "./bars"
import {
  categoryRoom,
  plotInsets,
  valueScale,
  widestText,
  type Size,
} from "./plot-room"

function Plot({
  model,
  display,
  options,
  size,
  body,
}: {
  model: BarchartModel
  display: Record<string, unknown>
  options: BarOptions
  size: Size
  body: Size
}) {
  const { resolved: theme } = useTheme()
  const [pointer, setPointer] = useState<Pointer | null>(null)
  const count = model.categories.length
  const widest = useMemo(
    () =>
      widestText(
        model.categories.map((category) =>
          truncateLabel(category.label, options.xTickMaxLength)
        )
      ),
    [model.categories, options.xTickMaxLength]
  )
  const room = useMemo(
    () => categoryRoom(model, size, widest, options),
    [model, size, widest, options]
  )
  const scale = useMemo(
    () => valueScale(model, room.valueLength),
    [model, room.valueLength]
  )
  const labelTexts = useMemo(() => {
    const format = axisFormat(scale.ticks, model.axis.unit, model.axis.decimals)
    return scale.ticks.map((tick) => ({ tick, text: format(tick) }))
  }, [scale.ticks, model.axis.unit, model.axis.decimals])
  const marks = useMemo(
    () =>
      model.thresholds
        ? thresholdMarks(model.thresholds, scale.min, scale.max)
        : null,
    [model.thresholds, scale.min, scale.max]
  )
  const { left, right, top, bottom, valueExtent } = plotInsets(
    model,
    room,
    widestText(labelTexts.map(({ text }) => text))
  )
  const plot = {
    width: size.width - left - right,
    height: size.height - top - bottom,
  }
  const groupWidth = shareOf(display, "groupWidth", 0.7)
  const barWidth = shareOf(display, "barWidth", 0.97)
  const layout: Layout = useMemo(
    () => ({
      orientation: model.orientation,
      plot: { width: plot.width, height: plot.height },
      min: scale.min,
      max: scale.max,
      scale: model.scale,
      count,
      slotCount: model.slotCount,
      groupWidth,
      barWidth,
    }),
    [
      model.orientation,
      model.scale,
      model.slotCount,
      plot.width,
      plot.height,
      scale.min,
      scale.max,
      count,
      groupWidth,
      barWidth,
    ]
  )
  const plotRef = useRef<HTMLDivElement>(null)
  const publish = useAnchorPublisher("barchart")
  useLayoutEffect(() => {
    const element = plotRef.current
    if (element === null) {
      publish(null)
      return
    }
    const { x, y } = rectWithin(element, surfaceOf(element))
    publish({ body, origin: { x, y }, layout, model })
  }, [publish, body, layout, model])
  const mode = showValuesOf(display)
  const textColors = useMemo(() => {
    const colors = new Map<string, string | undefined>()
    for (const row of model.bars) {
      for (const { color } of row) {
        if (colors.has(color)) continue
        const rgb = cssColorToRgb(resolveColor(color))
        colors.set(color, rgb ? readableText(rgb) : undefined)
      }
    }
    return colors
    // eslint-disable-next-line react-hooks/exhaustive-deps -- resolveColor reads the live theme tokens, so a theme flip must recompute the text colors
  }, [model.bars, theme])

  if (plot.width <= 0 || plot.height <= 0 || count === 0) return null

  function onMove(event: MouseEvent<SVGSVGElement>) {
    const box = event.currentTarget.getBoundingClientRect()
    const x = event.clientX - box.left
    const y = event.clientY - box.top
    setPointer({ ...hitTest(layout, model, x, y), x, y })
  }

  const hit = options.tooltip === "all" || pointer?.bar != null ? pointer : null
  const indexes =
    options.tooltip !== "hidden" && hit
      ? tooltipIndexes(model, hit, options)
      : []
  return (
    <div
      ref={plotRef}
      className="absolute"
      style={{ left, top, width: plot.width, height: plot.height }}
    >
      <svg
        role="img"
        aria-label={`Bar chart of ${count} categories and ${model.series.length} series`}
        width={plot.width}
        height={plot.height}
        viewBox={`0 0 ${plot.width} ${plot.height}`}
        className="block overflow-visible"
        onMouseMove={onMove}
        onMouseLeave={() => setPointer(null)}
      >
        <Bars
          model={model}
          layout={layout}
          ticks={scale.ticks}
          marks={marks}
          hovered={pointer}
          options={options}
        />
      </svg>
      <ValueAxis
        model={model}
        layout={layout}
        labels={labelTexts}
        extent={valueExtent}
      />
      <CategoryLabels
        model={model}
        layout={layout}
        labelWidth={room.labelWidth}
        gutter={left}
        rotation={room.rotation}
        options={options}
      />
      <ValueLabels
        model={model}
        layout={layout}
        mode={mode}
        textColors={textColors}
        fontSize={options.valueSize}
      />
      {hit && indexes.length > 0 ? (
        <BarTooltip
          model={model}
          pointer={hit}
          indexes={indexes}
          plot={plot}
          options={options}
        />
      ) : null}
    </div>
  )
}

const BarchartPanel: PanelRenderer = ({
  panel,
  frames,
  fields,
  display,
  zone,
  width,
  height,
  stateScope,
}) => {
  const options = useMemo(() => barOptions(display), [display])
  const source = useMemo(
    () => barSource(panel, frames, fields, display, zone),
    [panel, frames, fields, display, zone]
  )
  const entries = useMemo(() => legendEntries(source), [source])
  const legend = useSeriesLegend({
    stateKey: `${stateScope}:${panel.id}`,
    entries,
    options,
    width,
    height,
  })
  const model = useMemo(
    () => barchartModel(source, display, { width, height }, legend.hidden),
    [source, display, width, height, legend.hidden]
  )
  const { ref: plotRef, size: measured } = useElementSize<HTMLDivElement>()
  const estimate = {
    width: width - legend.width,
    height: height - (legend.placement === "bottom" ? 28 : 0),
  }
  const size = measured ?? estimate
  const body = useMemo(() => ({ width, height }), [width, height])
  return (
    <div
      data-orientation={model.orientation}
      data-categories={model.categories.length}
      data-series={model.series.length}
      data-legend={legend.placement ?? "hidden"}
      className={cn(
        "flex min-h-0 min-w-0",
        legend.placement === "right" ? "flex-row" : "flex-col"
      )}
      style={{ width, height }}
    >
      {model.reason ? (
        <p className="m-0 p-3 text-xs text-muted-foreground">{model.reason}</p>
      ) : (
        <>
          <div className="flex min-h-0 min-w-0 flex-1 flex-col">
            <div ref={plotRef} className="relative min-h-0 min-w-0 flex-1">
              <Plot
                model={model}
                display={display}
                options={options}
                size={size}
                body={body}
              />
            </div>
            {model.note ? (
              <p className="m-0 shrink-0 px-3 pb-1 text-xs text-muted-foreground">
                {model.note}
              </p>
            ) : null}
          </div>
          {legend.node}
        </>
      )}
    </div>
  )
}

export default BarchartPanel
