import { commonDecimals } from "@/lib/units"
import { fieldPropDefaults, type FieldProps, type Reducer } from "@/spec"

import { hashSlot, styleForSlot, type LineStyle, type SlotMap } from "../colors"
import { rangePosition, schemeColor } from "../color-scheme"
import {
  displayValue,
  effectiveColorMode,
  type FieldConfig,
} from "../field-config"
import { reduce } from "../reducers"
import { thresholdColor } from "../thresholds"
import type { AlignedSeries } from "./align"
import { pairedAt } from "./paired"
import {
  centeredRange,
  logRange,
  softRange,
  type LogBase,
  type ScaleKind,
} from "./axis-scale"
import type { TooltipSort } from "./tooltip-rows"
import {
  flag,
  oneOf,
  optionalNumber,
  optionalOneOf,
  optionalSortBy,
  reducerList,
} from "../display-read"

export type DrawStyle = FieldConfig["style"]
export type AxisKey = FieldConfig["axis"]

const axisKeys = [
  "left",
  "right",
  "hidden",
] as const satisfies readonly AxisKey[]
export type Interpolation = FieldConfig["lineInterpolation"]

export type StyledSeries = {
  key: string
  label: string
  color: string
  lineColor: string
  fillColor: string
  pointColor: string
  dash?: number[]
  line: LineStyle
  style: DrawStyle
  fill: number
  interpolation: Interpolation
  lineWidth: number
  points: FieldConfig["points"]
  pointSize: number
  pointShape: "circle" | "square"
  spanNulls: FieldConfig["spanNulls"]
  axis: AxisKey
  stack: FieldConfig["stack"]
  hidden: boolean
}

const isolatedPointSize = 8

export function autoPointSize(pointSize: number): number {
  return pointSize === fieldPropDefaults.pointSize
    ? isolatedPointSize
    : pointSize
}

export type LinePatterns = { dashed: number[]; dotted: number[] }

const seriesPatterns: LinePatterns = { dashed: [6, 4], dotted: [2, 3] }

function squareDash(lineWidth: number): number[] {
  const side = Math.max(lineWidth, 1)
  return [side, side]
}

export function linePattern(
  config: Pick<FieldConfig, "lineStyle" | "lineDash" | "lineWidth">,
  patterns: LinePatterns
): number[] | undefined {
  switch (config.lineStyle) {
    case "dashed":
      return config.lineDash ?? patterns.dashed
    case "dotted":
      return patterns.dotted
    case "square":
      return squareDash(config.lineWidth)
    default:
      return undefined
  }
}

const swatchLine: Record<FieldConfig["lineStyle"], LineStyle> = {
  solid: "solid",
  dashed: "dashed",
  dotted: "dotted",
  square: "dotted",
}

type PartColors = Pick<StyledSeries, "lineColor" | "fillColor" | "pointColor">

function partColors(
  color: string,
  config: Pick<FieldConfig, "lineColor" | "fillColor" | "pointColor">
): PartColors {
  const fixed = (part: string | undefined) =>
    part ? thresholdColor(part) : color
  return {
    lineColor: fixed(config.lineColor),
    fillColor: fixed(config.fillColor),
    pointColor: fixed(config.pointColor),
  }
}

function stackSafeInterpolation(
  interpolation: Interpolation,
  stack: FieldConfig["stack"]
): Interpolation {
  return stack === "none" ? interpolation : "linear"
}

type ColoredSeries = Pick<AlignedSeries, "key" | "label" | "values">

type Range = { min: number | undefined; max: number | undefined }

const shadeFloorPercent = 45

function dataRange(aligned: readonly ColoredSeries[]): Range {
  let min: number | undefined
  let max: number | undefined
  for (const { values } of aligned) {
    for (const value of values) {
      if (typeof value !== "number" || !Number.isFinite(value)) continue
      if (min === undefined || value < min) min = value
      if (max === undefined || value > max) max = value
    }
  }
  return { min, max }
}

function colorValue(series: ColoredSeries, config: FieldConfig): number | null {
  return reduce(
    series.values,
    config.colorBy === "last" ? "lastNotNull" : config.colorBy
  )
}

function shadeOf(base: string, position: number, count: number): string {
  if (count < 2) return base
  const percent = Math.round(
    100 - ((100 - shadeFloorPercent) * position) / (count - 1)
  )
  return `color-mix(in oklab, ${base} ${percent}%, var(--background))`
}

function seriesColors(
  aligned: readonly ColoredSeries[],
  configs: readonly FieldConfig[],
  slotColors: readonly string[]
): string[] {
  const range = dataRange(aligned)
  const shaded = aligned.flatMap((_, index) => {
    const config = pairedAt(configs, index)
    return effectiveColorMode(config) === "shades" && !config.hidden
      ? [index]
      : []
  })
  return aligned.map((series, index) => {
    const config = pairedAt(configs, index)
    const slotColor = pairedAt(slotColors, index)
    const fixed = config.color ? thresholdColor(config.color) : slotColor
    switch (effectiveColorMode(config)) {
      case "fixed":
        return fixed
      case "shades":
        return shadeOf(fixed, shaded.indexOf(index), shaded.length)
      case "paletteByName":
        return styleForSlot(hashSlot(series.label)).color
      case "thresholds": {
        const value = colorValue(series, config)
        return (
          displayValue(value, config, {
            ...(range.min === undefined ? {} : { fieldMin: range.min }),
            ...(range.max === undefined ? {} : { fieldMax: range.max }),
          }).threshold.color ?? slotColor
        )
      }
      case "scheme": {
        const value = colorValue(series, config)
        const min = config.min ?? range.min
        const max = config.max ?? range.max
        if (
          !config.colorScheme ||
          value === null ||
          min === undefined ||
          max === undefined
        ) {
          return slotColor
        }
        return schemeColor(config.colorScheme, rangePosition(value, min, max))
      }
      default:
        return slotColor
    }
  })
}

export function seriesStyles(
  aligned: readonly ColoredSeries[],
  configs: readonly FieldConfig[],
  slots: SlotMap
): StyledSeries[] {
  const slotStyles = aligned.map(({ key }) => styleForSlot(slots.get(key) ?? 0))
  const colors = seriesColors(
    aligned,
    configs,
    slotStyles.map(({ color }) => color)
  )
  return aligned.map(({ key, label }, index) => {
    const config = pairedAt(configs, index)
    const slot = pairedAt(slotStyles, index)
    const color = pairedAt(colors, index)
    const pattern = linePattern(config, seriesPatterns)
    const dash = pattern ?? slot.dash
    return {
      key,
      label,
      color,
      ...partColors(color, config),
      ...(dash === undefined ? {} : { dash }),
      line: pattern ? swatchLine[config.lineStyle] : slot.line,
      style: config.style,
      fill: config.fill,
      interpolation: stackSafeInterpolation(
        config.lineInterpolation,
        config.stack
      ),
      lineWidth: config.lineWidth,
      points: config.points,
      pointSize: config.pointSize,
      pointShape: config.pointShape ?? "circle",
      spanNulls: config.spanNulls,
      axis: config.axis,
      stack: config.stack,
      hidden: config.hidden,
    }
  })
}

export function fillPercent(style: DrawStyle, fill: number): number {
  if (style === "bars") return fill || 100
  return style === "line" ? fill : 0
}

export function fillStyle(stroke: string, percent: number): string {
  return `color-mix(in oklab, ${stroke} ${percent}%, transparent)`
}

export const scaleOf: Record<AxisKey, string> = {
  left: "y",
  right: "y2",
  hidden: "y3",
}

export type AxisSettings = {
  unit?: string | undefined
  decimals?: number | undefined
  min?: number | undefined
  max?: number | undefined
  percent: boolean
  tight?: boolean | undefined
  label?: string | undefined
  softMin?: number | undefined
  softMax?: number | undefined
  scale?: ScaleKind | undefined
  logBase?: LogBase | undefined
  linearThreshold?: number | undefined
  centeredZero?: boolean | undefined
  width?: number | undefined
  grid?: boolean | undefined
  border?: boolean | undefined
  color?: FieldConfig["axisColor"] | undefined
}

export type PanelAxis = Pick<
  FieldProps,
  | "unit"
  | "decimals"
  | "min"
  | "max"
  | "axisLabel"
  | "axisSoftMin"
  | "axisSoftMax"
  | "scale"
  | "logBase"
  | "linearThreshold"
  | "axisCenteredZero"
  | "axisWidth"
  | "axisGrid"
  | "axisBorder"
  | "axisColor"
>

export type AxesInUse = Partial<Record<AxisKey, AxisSettings>>

export function settingsOf(props: PanelAxis): AxisSettings {
  return {
    unit: props.unit,
    decimals: props.decimals,
    min: props.min,
    max: props.max,
    percent: false,
    label: props.axisLabel,
    softMin: props.axisSoftMin,
    softMax: props.axisSoftMax,
    scale: props.scale,
    logBase: props.logBase,
    linearThreshold: props.linearThreshold,
    centeredZero: props.axisCenteredZero,
    width: props.axisWidth,
    grid: props.axisGrid,
    border: props.axisBorder,
    color: props.axisColor,
  }
}

export function axesInUse(
  series: readonly Pick<StyledSeries, "axis" | "stack">[],
  configs: readonly FieldConfig[],
  panel: PanelAxis,
  ghostCount: number
): AxesInUse {
  const axes: AxesInUse = {}
  series.forEach(({ axis, stack }, index) => {
    const existing = axes[axis]
    if (!existing) {
      axes[axis] = {
        ...settingsOf(pairedAt(configs, index)),
        percent: stack === "percent",
      }
    } else if (stack === "percent") {
      axes[axis] = { ...existing, percent: true }
    }
  })
  if (ghostCount > 0 && !axes.left) axes.left = settingsOf(panel)
  for (const key of axisKeys) {
    const axis = axes[key]
    if (axis?.percent) {
      axes[key] = {
        ...axis,
        unit: "percentunit",
        min: undefined,
        max: undefined,
      }
    }
  }
  return axes
}

export function firstStackMode(
  series: readonly Pick<StyledSeries, "stack">[]
): FieldConfig["stack"] {
  return series.find(({ stack }) => stack !== "none")?.stack ?? "none"
}

function paddedRange(min: number, max: number): [number, number] {
  const pad = max === min ? Math.abs(min) * 0.05 : (max - min) * 0.05
  return [min - pad, max + pad]
}

function autoRange(min: number, max: number): [number, number] {
  if (min >= 0) {
    if (max <= 0) return [0, 1]
    return [0, max + max * 0.05]
  }
  return paddedRange(min, max)
}

function percentRange(min: number, max: number): [number, number] {
  const lo = min < 0 ? -1 : 0
  const hi = max > 0 ? 1 : lo === -1 ? 0 : 1
  return [lo, hi]
}

function positive(value: number | undefined): number | undefined {
  return value !== undefined && value > 0 ? value : undefined
}

function logAxisRange(
  axis: AxisSettings,
  min: number,
  max: number
): [number, number] {
  const base = axis.logBase === 2 ? 2 : 10
  const [softLo, softHi] = softRange(
    logRange(min, max, base),
    positive(axis.softMin),
    positive(axis.softMax)
  )
  const lo = positive(axis.min) ?? softLo
  let hi = positive(axis.max) ?? softHi
  if (hi <= lo) hi = lo * base
  return [lo, hi]
}

export function axisRange(
  axis: AxisSettings,
  min: number | null,
  max: number | null
): [number, number] | [null, null] {
  if (min === null || max === null) return [null, null]
  if (axis.percent) return percentRange(min, max)
  if (axis.scale === "log") return logAxisRange(axis, min, max)
  const auto = axis.tight ? paddedRange(min, max) : autoRange(min, max)
  const widened = softRange(auto, axis.softMin, axis.softMax)
  const [softLo, softHi] = axis.centeredZero ? centeredRange(widened) : widened
  const lo = axis.min ?? softLo
  let hi = axis.max ?? softHi
  if (hi <= lo) hi = lo + 1
  return [lo, hi]
}

export function formatTogether(
  items: readonly { value: number | null; config: FieldConfig }[]
): string[] {
  const groupOf = ({ config }: { config: FieldConfig }) =>
    `${config.unit ?? ""}\u0000${config.decimals ?? ""}`
  const groups = new Map<
    string,
    { config: FieldConfig; values: (number | null)[] }
  >()
  for (const { value, config } of items) {
    const key = groupOf({ config })
    const group = groups.get(key) ?? { config, values: [] }
    group.values.push(value)
    groups.set(key, group)
  }
  const decimals = new Map(
    [...groups].map(([key, { config, values }]) => [
      key,
      commonDecimals(values, config.unit, config.decimals),
    ])
  )
  return items.map((item) => {
    const places = decimals.get(groupOf(item))
    return displayValue(
      item.value,
      item.config,
      places === undefined ? {} : { decimals: places }
    ).text
  })
}

export type TimeseriesDisplay = {
  legend: "bottom" | "right" | "hidden"
  legendValues: Reducer[]
  legendMode?: "list" | "table" | undefined
  legendSortBy?: "name" | Reducer | undefined
  legendSortDesc: boolean
  legendWidth?: number | undefined
  legendHideZero: boolean
  legendHideEmpty: boolean
  tooltip: "single" | "all" | "hidden"
  tooltipSort: TooltipSort
  tooltipHideZeros: boolean
  tooltipCumulative: boolean
  tooltipMaxWidth?: number | undefined
  tooltipMaxHeight?: number | undefined
  xAxis: "shown" | "hidden"
}

export function timeseriesDisplay(
  display: Record<string, unknown>
): TimeseriesDisplay {
  return {
    legend: oneOf(display.legend, ["bottom", "right", "hidden"], "bottom"),
    legendValues: reducerList(display.legendValues),
    legendMode: optionalOneOf(display.legendMode, ["list", "table"]),
    legendSortBy: optionalSortBy(display.legendSortBy),
    legendSortDesc: flag(display.legendSortDesc),
    legendWidth: optionalNumber(display.legendWidth),
    legendHideZero: flag(display.legendHideZero),
    legendHideEmpty: flag(display.legendHideEmpty),
    tooltip: oneOf(display.tooltip, ["single", "all", "hidden"], "single"),
    tooltipSort: oneOf(display.tooltipSort, ["none", "asc", "desc"], "desc"),
    tooltipHideZeros: flag(display.tooltipHideZeros),
    tooltipCumulative: flag(display.tooltipCumulative),
    tooltipMaxWidth: optionalNumber(display.tooltipMaxWidth),
    tooltipMaxHeight: optionalNumber(display.tooltipMaxHeight),
    xAxis: oneOf(display.xAxis, ["shown", "hidden"], "shown"),
  }
}
