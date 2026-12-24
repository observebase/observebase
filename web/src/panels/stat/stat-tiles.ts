import { commonDecimals, formatValueParts } from "@/lib/units"
import type { WireField } from "@/panels/frames"
import {
  displayValue,
  fieldRange,
  type DisplayValue,
  type FieldConfig,
  type FieldResolver,
  type LinkScope,
} from "@/panels/field-config"
import { reduceItems, reduceOptionsOf } from "@/panels/reduce-items"
import type { ThresholdState } from "@/panels/thresholds"
import type { PreparedFrame } from "@/panels/transforms"
import type { Reducer } from "@/spec"
import {
  flag,
  oneOf,
  optionalNumber,
  optionalOneOf,
  reducerOr,
} from "../display-read"

type ColorMode = "value" | "background" | "none"
type TextMode = "value" | "name" | "valueAndName" | "none"
type Orientation = "auto" | "horizontal" | "vertical"
type PercentChangeColor = "standard" | "inverted" | "value"

export type StatDisplay = {
  reduce: Reducer
  colorMode: ColorMode
  graph: boolean
  graphStyle?: "area" | "line"
  orientation: Orientation
  textMode?: TextMode
  allValues?: boolean
  limit?: number
  fields?: string
  justify?: "auto" | "center"
  titleSize?: number
  valueSize?: number
  percentSize?: number
  percentChange?: boolean
  percentChangeColor?: PercentChangeColor
  wideLayout?: boolean
}

export function statDisplay(display: Record<string, unknown>): StatDisplay {
  const graphStyle = optionalOneOf(display.graphStyle, ["area", "line"])
  const textMode = optionalOneOf(display.textMode, [
    "value",
    "name",
    "valueAndName",
    "none",
  ])
  const limit = optionalNumber(display.limit)
  const justify = optionalOneOf(display.justify, ["auto", "center"])
  const titleSize = optionalNumber(display.titleSize)
  const valueSize = optionalNumber(display.valueSize)
  const percentSize = optionalNumber(display.percentSize)
  const percentChangeColor = optionalOneOf(display.percentChangeColor, [
    "standard",
    "inverted",
    "value",
  ])
  return {
    reduce: reducerOr(display.reduce, "lastNotNull"),
    colorMode: oneOf(
      display.colorMode,
      ["value", "background", "none"],
      "value"
    ),
    graph: flag(display.graph),
    orientation: oneOf(
      display.orientation,
      ["auto", "horizontal", "vertical"],
      "auto"
    ),
    ...(graphStyle === undefined ? {} : { graphStyle }),
    ...(textMode === undefined ? {} : { textMode }),
    ...(typeof display.allValues === "boolean"
      ? { allValues: display.allValues }
      : {}),
    ...(limit === undefined ? {} : { limit }),
    ...(typeof display.fields === "string" ? { fields: display.fields } : {}),
    ...(justify === undefined ? {} : { justify }),
    ...(titleSize === undefined ? {} : { titleSize }),
    ...(valueSize === undefined ? {} : { valueSize }),
    ...(percentSize === undefined ? {} : { percentSize }),
    ...(typeof display.percentChange === "boolean"
      ? { percentChange: display.percentChange }
      : {}),
    ...(percentChangeColor === undefined ? {} : { percentChangeColor }),
    ...(typeof display.wideLayout === "boolean"
      ? { wideLayout: display.wideLayout }
      : {}),
  }
}

export type ChangeDirection = "up" | "down" | "flat"
export type ChangeTone = "ok" | "critical" | "value" | "none"

type PercentChange = {
  direction: ChangeDirection
  text: string
  word: "up" | "down" | "unchanged"
}

export type StatTile = {
  key: string
  name: string
  seriesName: string
  fieldName: string
  labels: Record<string, string> | undefined
  value: number | null
  text: string
  amount: string
  unit: string
  color: string | null
  threshold: ThresholdState
  points: [number, number][]
  change: PercentChange | null
  config: FieldConfig
  frame: PreparedFrame
  row: number
}

function percentChange(
  points: readonly [number, number][]
): PercentChange | null {
  const head = points[0]
  const tail = points.at(-1)
  if (points.length < 2 || head === undefined || tail === undefined) return null
  const first = head[1]
  const last = tail[1]
  if (first === 0) return null
  const percent = ((last - first) / Math.abs(first)) * 100
  const magnitude = Math.abs(percent)
  const rounded = Number(magnitude.toFixed(magnitude < 10 ? 1 : 0))
  if (rounded === 0) {
    return { direction: "flat", text: "0%", word: "unchanged" }
  }
  const direction = percent > 0 ? "up" : "down"
  return { direction, text: `${rounded}%`, word: direction }
}

export function changeTone(
  direction: ChangeDirection,
  mode: PercentChangeColor
): ChangeTone {
  if (direction === "flat") return "none"
  if (mode === "value") return "value"
  const rising = direction === "up"
  return rising === (mode === "standard") ? "ok" : "critical"
}

function amountAndUnit(
  shown: DisplayValue,
  unit: string | undefined,
  decimals: number | undefined
) {
  if (shown.mapped || shown.numeric === null) {
    return { amount: shown.text, unit: "" }
  }
  const parts = formatValueParts(shown.numeric, unit, decimals)
  return {
    amount: `${parts.prefix}${parts.amount}`,
    unit: parts.suffix.trim(),
  }
}

function sparkline(frame: PreparedFrame, field: WireField): [number, number][] {
  const time = frame.fields.find((candidate) => candidate.type === "time")
  if (!time) return []
  const points: [number, number][] = []
  field.values.forEach((value, index) => {
    const at = time.values[index]
    if (
      typeof at === "number" &&
      typeof value === "number" &&
      Number.isFinite(value)
    ) {
      points.push([at, value])
    }
  })
  return points
}

export function statTiles(
  frames: PreparedFrame[],
  fields: FieldResolver,
  display: Partial<StatDisplay>,
  unit: string | undefined,
  zone: string | undefined
): StatTile[] {
  const entries = reduceItems(
    frames,
    fields,
    reduceOptionsOf("stat", display),
    zone
  )
  const decimals = commonDecimals(
    entries.map((entry) => entry.value),
    unit
  )
  return entries.map(
    ({ key, label, frame, field, config, value, raw, row }) => {
      const seriesName = fields.seriesName(frame, field)
      const range = fieldRange(field)
      const points = row === undefined ? sparkline(frame, field) : []
      const shown = displayValue(raw, config, {
        ...(decimals === undefined ? {} : { decimals }),
        ...(range.min === undefined ? {} : { fieldMin: range.min }),
        ...(range.max === undefined ? {} : { fieldMax: range.max }),
      })
      return {
        key,
        name: label,
        seriesName,
        fieldName: field.name,
        labels: frame.labels,
        value,
        text: shown.text,
        ...amountAndUnit(shown, config.unit, config.decimals ?? decimals),
        color: shown.color,
        threshold: shown.threshold,
        points,
        change: percentChange(points),
        config,
        frame,
        row: row ?? field.values.length - 1,
      }
    }
  )
}

type BaseScope = Omit<
  LinkScope,
  "row" | "seriesName" | "fieldName" | "value" | "valueText"
>

export function statScope(tile: StatTile, scope: BaseScope): LinkScope {
  return {
    ...scope,
    row: { frame: tile.frame, index: tile.row },
    ...(tile.labels === undefined ? {} : { labels: tile.labels }),
    seriesName: tile.seriesName,
    fieldName: tile.fieldName,
    value: tile.value,
    valueText: tile.text,
  }
}
