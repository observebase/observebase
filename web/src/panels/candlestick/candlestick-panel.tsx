import { useMemo } from "react"
import uPlot from "uplot"

import { cn } from "@/lib/utils"

import { resolveColor } from "../colors"
import { dataRenderers } from "../index"
import { alignFrames } from "../timeseries/align"
import { shapeNulls } from "../timeseries/gaps"
import { plotColumn, plotXs } from "../timeseries/plot-data"
import type { Cell } from "../timeseries/stack"
import { LegendSwatch } from "../legend/legend"
import { TimeseriesChart } from "../timeseries/timeseries-panel"
import type { PanelRenderer, PanelRendererProps } from "../types"
import { Unsupported } from "../unsupported"
import { useJsonStable } from "../use-json-stable"
import {
  bodyWidth,
  candleConfigs,
  candleOptions,
  directionColors,
  directions,
  minSpacing,
  roleLabels,
  rowColors,
  selectCandles,
  volumeHeight,
  type CandleColumn,
  type CandleMode,
  type CandleOptions,
  type CandleRole,
  type CandleStyle,
  type Direction,
  type ColorStrategy,
} from "./candles"
import { candlestickLegend } from "./candlestick-legend"

const directionLabels: Record<Direction, string> = {
  up: "Up",
  down: "Down",
  flat: "Flat",
}

const legendBottomHeight = 28
const legendRightWidth = 96

type Paint = {
  mode: CandleMode
  candleStyle: CandleStyle
  colorStrategy: ColorStrategy
  upColor: string
  downColor: string
  flatColor?: string
  columns: Partial<Record<CandleRole, number>>
}

function candlesPlugin(paint: Paint): uPlot.Plugin {
  const { mode, candleStyle, colorStrategy, columns } = paint
  return {
    hooks: {
      draw: (u) => {
        const { ctx } = u
        const { left, top, width, height } = u.bbox
        const ratio = uPlot.pxRatio
        const stroke = Math.max(1, Math.round(ratio))
        const xs = plotXs(u)
        const column = (role: CandleRole): readonly Cell[] => {
          const index = columns[role]
          return index === undefined ? [] : plotColumn(u, index)
        }
        const open = column("open")
        const high = column("high")
        const low = column("low")
        const close = column("close")
        const volume = column("volume")
        const centers = xs.map((x) => u.valToPos(x, "x", true))
        const size = bodyWidth(minSpacing(centers), ratio)
        const half = Math.round(size / 2)
        const resolved = new Map<string, string>()
        const fills = rowColors(open, close, xs.length, paint).map((color) => {
          const known = resolved.get(color) ?? resolveColor(color)
          resolved.set(color, known)
          return known
        })
        const moves = directions(open, close, colorStrategy)
        const at = (value: number) => Math.round(u.valToPos(value, "y", true))

        ctx.save()
        ctx.beginPath()
        ctx.rect(left, top, width, height)
        ctx.clip()

        if (mode !== "candles") {
          const maxVolume = volume.reduce<number>(
            (best, value) =>
              typeof value === "number" && value > best ? value : best,
            0
          )
          centers.forEach((center, row) => {
            const bar = volumeHeight(volume[row], maxVolume, height)
            const fill = fills[row]
            if (bar <= 0 || fill === undefined) return
            ctx.fillStyle = fill
            ctx.fillRect(
              Math.round(center) - half,
              Math.round(top + height - bar),
              half * 2,
              Math.max(stroke, Math.round(bar))
            )
          })
        }

        if (mode !== "volume") {
          centers.forEach((center, row) => {
            const direction = moves[row]
            const fill = fills[row]
            const hi = high[row]
            const lo = low[row]
            const opened = open[row]
            const closed = close[row]
            if (
              !direction ||
              fill === undefined ||
              typeof hi !== "number" ||
              typeof lo !== "number" ||
              typeof opened !== "number" ||
              typeof closed !== "number"
            ) {
              return
            }
            const x = Math.round(center)
            const yHigh = at(hi)
            const yLow = at(lo)
            const yOpen = at(opened)
            const yClose = at(closed)
            ctx.fillStyle = fill
            ctx.fillRect(
              x - Math.floor(stroke / 2),
              yHigh,
              stroke,
              Math.max(stroke, yLow - yHigh)
            )
            if (candleStyle === "candles") {
              ctx.fillRect(
                x - half,
                Math.min(yOpen, yClose),
                half * 2,
                Math.max(stroke, Math.abs(yClose - yOpen))
              )
            } else {
              ctx.fillRect(x - half, yOpen, half, stroke)
              ctx.fillRect(x, yClose, half, stroke)
            }
          })
        }
        ctx.restore()
      },
    },
  }
}

function paintOf(options: CandleOptions, columns: CandleColumn[]): Paint {
  const placed: Partial<Record<CandleRole, number>> = {}
  columns.forEach(({ role }, index) => {
    placed[role] = index + 1
  })
  return {
    mode: options.mode,
    candleStyle: options.candleStyle,
    colorStrategy: options.colorStrategy,
    upColor: options.upColor,
    downColor: options.downColor,
    ...(options.flatColor === undefined
      ? {}
      : { flatColor: options.flatColor }),
    columns: placed,
  }
}

function useCandles(
  { fields, display, meta }: PanelRendererProps,
  options: CandleOptions,
  selection: ReturnType<typeof selectCandles>
) {
  const legend = candlestickLegend(display)
  const source = selection.reason === null ? selection.frame : null
  const columns = useMemo(
    () => (selection.reason === null ? selection.columns : []),
    [selection]
  )
  const placed = useMemo(() => {
    const labels = new Map(
      columns.map(({ role, field }) => [field, roleLabels[role]])
    )
    return source
      ? alignFrames(
          [source],
          (_frame, field) => labels.get(field) ?? field.name
        )
      : null
  }, [source, columns])
  const configs = useMemo(
    () =>
      placed
        ? candleConfigs(
            placed.series,
            columns,
            fields.configFor,
            legend === "series"
          )
        : [],
    [placed, columns, fields, legend]
  )
  const aligned = useMemo(
    () => (placed ? shapeNulls(placed, configs, meta) : null),
    [placed, configs, meta]
  )
  const rowColor = useMemo(() => {
    if (!aligned) return undefined
    const values = (role: CandleRole) => {
      const index = columns.findIndex((column) => column.role === role)
      return aligned.series[index]?.values ?? []
    }
    const colors = rowColors(
      values("open"),
      values("close"),
      aligned.xs.length,
      options
    )
    return (row: number) => colors[row]
  }, [aligned, columns, options])
  return { columns, aligned, configs, rowColor }
}

function chartDisplayOf(
  display: Record<string, unknown>,
  options: CandleOptions,
  hasOtherSeries: boolean
): Record<string, unknown> {
  const tooltip = options.tooltip === "hidden" ? "hidden" : "all"
  if (candlestickLegend(display) === "series") return { ...display, tooltip }
  return {
    ...display,
    legend: hasOtherSeries ? options.legend : "hidden",
    legendValues: [],
    tooltip,
  }
}

function DirectionLegend({ options }: { options: CandleOptions }) {
  const right = options.legend === "right"
  const shades = directionColors(options)
  const legendDirections = options.flatColor
    ? (["up", "down", "flat"] as const)
    : (["up", "down"] as const)
  return (
    <ul
      aria-label="Legend"
      className={cn(
        "m-0 flex list-none items-center gap-3 p-0 text-xs text-muted-foreground",
        right ? "flex-col items-start justify-center px-2" : "justify-center"
      )}
      style={
        right ? { width: legendRightWidth } : { height: legendBottomHeight }
      }
    >
      {legendDirections.map((direction) => (
        <li key={direction} className="flex items-center gap-1.5">
          <LegendSwatch color={shades[direction]} line="solid" style="bars" />
          {directionLabels[direction]}
        </li>
      ))}
    </ul>
  )
}

const CandlestickPanel: PanelRenderer = (props) => {
  const { frames, display, width, height } = props
  const options = useMemo(() => candleOptions(display), [display])
  const legend = candlestickLegend(display)
  const stableOptions = useJsonStable(options)
  const selection = useMemo(
    () => selectCandles(frames, stableOptions),
    [frames, stableOptions]
  )
  const { columns, aligned, configs, rowColor } = useCandles(
    props,
    options,
    selection
  )
  const paint = useJsonStable(paintOf(options, columns))
  const draw = useMemo(() => candlesPlugin(paint), [paint])

  if (selection.reason !== null) {
    return (
      <p className="m-0 p-3 text-xs text-muted-foreground">
        {selection.reason}
      </p>
    )
  }
  if (!aligned || aligned.series.length === 0 || aligned.xs.length === 0) {
    const Table = dataRenderers.table
    return Table ? <Table {...props} /> : <Unsupported />
  }

  const legendShown = legend === "upDown"
  const right = options.legend === "right"
  const chartWidth = width - (legendShown && right ? legendRightWidth : 0)
  const chartHeight = height - (legendShown && !right ? legendBottomHeight : 0)

  return (
    <div
      className={cn("flex", right ? "flex-row" : "flex-col")}
      style={{ width, height }}
    >
      <TimeseriesChart
        {...props}
        display={chartDisplayOf(
          display,
          options,
          columns.length < aligned.series.length
        )}
        width={chartWidth}
        height={chartHeight}
        aligned={aligned}
        configs={configs}
        draw={draw}
        painted={columns.length}
        rowColor={rowColor}
      />
      {legendShown ? <DirectionLegend options={options} /> : null}
    </div>
  )
}

export default CandlestickPanel
