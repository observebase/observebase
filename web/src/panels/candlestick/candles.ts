import type { FieldConfig } from "../field-config"
import { thresholdColor } from "../thresholds"
import type { AlignedSeries } from "../timeseries/align"
import type { Cell } from "../timeseries/stack"
import {
  matchesName,
  type PreparedField,
  type PreparedFrame,
} from "../transforms"

export type CandleMode = "candles+volume" | "candles" | "volume"
export type CandleStyle = "candles" | "ohlcbars"
export type ColorStrategy = "open-close" | "close-close"
export type Direction = "up" | "down" | "flat"
export type CandleRole = "open" | "high" | "low" | "close" | "volume"

export type CandleOptions = {
  mode: CandleMode
  candleStyle: CandleStyle
  colorStrategy: ColorStrategy
  upColor: string
  downColor: string
  flatColor?: string
  legend: "bottom" | "right" | "hidden"
  tooltip: "single" | "all" | "hidden"
  includeAllFields: boolean
  names: Partial<Record<CandleRole, string>>
}

export type CandleColumn = { role: CandleRole; field: PreparedField }

export type CandleSelection =
  | { reason: string }
  | { reason: null; frame: PreparedFrame; columns: CandleColumn[] }

export const noCandlesReason =
  "A candlestick needs open, high, low and close fields."
export const noVolumeReason = "A candlestick needs a volume field."

const volumeShare = 0.2

const priceRoles = ["open", "high", "low", "close"] as const
const maxBodyWidth = 64

export const roleLabels: Record<CandleRole, string> = {
  open: "Open",
  high: "High",
  low: "Low",
  close: "Close",
  volume: "Volume",
}

function textOf(value: unknown, fallback: string): string {
  return typeof value === "string" && value !== "" ? value : fallback
}

export function candleOptions(display: Record<string, unknown>): CandleOptions {
  const names: CandleOptions["names"] = {}
  for (const role of [...priceRoles, "volume"] as const) {
    const name = display[role]
    if (typeof name === "string" && name !== "") names[role] = name
  }
  const flatColor = textOf(display.flatColor, "") || undefined
  return {
    mode:
      display.mode === "candles" || display.mode === "volume"
        ? display.mode
        : "candles+volume",
    candleStyle: display.candleStyle === "ohlcbars" ? "ohlcbars" : "candles",
    colorStrategy:
      display.colorStrategy === "close-close" ? "close-close" : "open-close",
    upColor: textOf(display.upColor, "ok"),
    downColor: textOf(display.downColor, "critical"),
    ...(flatColor === undefined ? {} : { flatColor }),
    legend:
      display.legend === "right" || display.legend === "hidden"
        ? display.legend
        : "bottom",
    tooltip:
      display.tooltip === "all" || display.tooltip === "hidden"
        ? display.tooltip
        : "single",
    includeAllFields: display.includeAllFields === true,
    names,
  }
}

function findCandleField(
  frame: PreparedFrame,
  role: CandleRole,
  explicit: string | undefined
): PreparedField | undefined {
  const numbers = frame.fields.filter((field) => field.type === "number")
  const named =
    explicit === undefined
      ? undefined
      : numbers.find((field) => matchesName(frame, field, explicit))
  return named ?? numbers.find((field) => field.name.toLowerCase() === role)
}

function columnsFor(
  frame: PreparedFrame,
  options: CandleOptions
): CandleColumn[] | null {
  const find = (role: CandleRole) =>
    findCandleField(frame, role, options.names[role])
  const prices = priceRoles.flatMap((role) => {
    const field = find(role)
    return field ? [{ role, field }] : []
  })
  const hasPrices = prices.length === priceRoles.length
  const volume = find("volume")
  const columns: CandleColumn[] = hasPrices ? prices : []
  if (options.mode !== "volume" && !hasPrices) return null
  if (options.mode !== "candles") {
    if (!volume) return options.mode === "volume" ? null : columns
    columns.push({ role: "volume", field: volume })
  }
  return columns
}

export function selectCandles(
  frames: readonly PreparedFrame[],
  options: CandleOptions
): CandleSelection {
  for (const frame of frames) {
    const time = frame.fields.find((field) => field.type === "time")
    const columns = time ? columnsFor(frame, options) : null
    if (time && columns) {
      const used = new Set(columns.map((c) => c.field))
      const extras = options.includeAllFields
        ? frame.fields.filter(
            (field) => field.type === "number" && !used.has(field)
          )
        : []
      return {
        reason: null,
        frame: {
          ...frame,
          fields: [time, ...columns.map((c) => c.field), ...extras],
        },
        columns,
      }
    }
  }
  return {
    reason: options.mode === "volume" ? noVolumeReason : noCandlesReason,
  }
}

function isNumber(value: Cell): value is number {
  return typeof value === "number" && Number.isFinite(value)
}

export function directions(
  open: readonly Cell[],
  close: readonly Cell[],
  strategy: ColorStrategy
): (Direction | null)[] {
  let previousClose: number | null = null
  return close.map((value, row) => {
    if (!isNumber(value)) return null
    const own = open[row]
    const reference = strategy === "open-close" ? own : (previousClose ?? own)
    previousClose = value
    if (!isNumber(reference)) return null
    if (value === reference) return "flat"
    return value > reference ? "up" : "down"
  })
}

export function directionColors(
  options: Pick<CandleOptions, "upColor" | "downColor" | "flatColor">
): Record<Direction, string> {
  const up = thresholdColor(options.upColor)
  return {
    up,
    down: thresholdColor(options.downColor),
    flat: options.flatColor ? thresholdColor(options.flatColor) : up,
  }
}

export function rowColors(
  open: readonly Cell[],
  close: readonly Cell[],
  rows: number,
  options: Pick<
    CandleOptions,
    "colorStrategy" | "upColor" | "downColor" | "flatColor"
  >
): string[] {
  const colors = directionColors(options)
  const moves = directions(open, close, options.colorStrategy)
  return Array.from({ length: rows }, (_, row) => colors[moves[row] ?? "up"])
}

export function minSpacing(positions: readonly number[]): number {
  let spacing = Infinity
  let previous: number | undefined
  for (const position of positions) {
    if (previous !== undefined) {
      const gap = position - previous
      if (gap > 0 && gap < spacing) spacing = gap
    }
    previous = position
  }
  return spacing
}

export function bodyWidth(spacing: number, ratio: number): number {
  return Math.max(ratio, Math.min(spacing * 0.7, maxBodyWidth * ratio))
}

export function volumeHeight(
  value: Cell,
  maxVolume: number,
  plotHeight: number
): number {
  if (!isNumber(value) || value <= 0 || maxVolume <= 0) return 0
  return (value / maxVolume) * plotHeight * volumeShare
}

function candleColumnConfig(
  config: FieldConfig,
  role: CandleRole,
  listed: boolean
): FieldConfig {
  const column: FieldConfig = {
    ...config,
    style: "line",
    fill: 0,
    stack: "none",
    hidden: false,
    hideInLegend: listed ? config.hideInLegend : true,
    nullAsZero: false,
    axis: role === "volume" ? "hidden" : "left",
  }
  delete column.insertNulls
  delete column.valueTransform
  delete column.fillBelowTo
  return column
}

export function candleConfigs(
  series: readonly Pick<AlignedSeries, "frame" | "field">[],
  columns: readonly CandleColumn[],
  configFor: (frame: PreparedFrame, field: PreparedField) => FieldConfig,
  listed: boolean
): FieldConfig[] {
  const roles = new Map(columns.map(({ role, field }) => [field, role]))
  return series.map(({ frame, field }) => {
    const config = configFor(frame, field)
    const role = roles.get(field)
    return role === undefined
      ? config
      : candleColumnConfig(config, role, listed)
  })
}
