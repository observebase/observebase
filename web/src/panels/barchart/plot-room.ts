import { axisTicks } from "@/lib/axis-ticks"

import { logTicks, symlogTicks } from "../value-axis"
import {
  chooseRotation,
  labelHeight,
  rotatedExtent,
  rotatedOverhang,
  type BarOptions,
  type BarchartModel,
} from "./barchart-model"

const padTop = 8
export const padRight = 12
const padSide = 12
const axisThickness = 24
const characterWidth = 7
const axisGap = 16
const tickSpacing = 32
const horizontalTickSpacing = 72
const maxLabelWidth = 120
export const maxRotatedLabelWidth = 160
const sidebarShare = 0.4
export const axisLabelThickness = 18
export const rotatedPad = 8
const valueAxisEstimate = 56

export type Size = { width: number; height: number }

type AxisSettings = BarchartModel["axis"]["settings"]

export function textWidth(text: string): number {
  return text.length * characterWidth
}

export function widestText(texts: readonly string[]): number {
  return Math.max(0, ...texts.map(textWidth))
}

function valueAxisExtent(settings: AxisSettings, natural: number): number {
  if (settings.side === "hidden") return 0
  return (settings.width ?? natural) + (settings.label ? axisLabelThickness : 0)
}

function categoryLength(
  vertical: boolean,
  { side }: AxisSettings,
  size: Size,
  valueExtent: number
): number {
  const atEnd = side === "end"
  if (vertical) {
    return (
      size.width -
      (side === "start" ? valueExtent : padSide) -
      (atEnd ? valueExtent : padRight)
    )
  }
  return (
    size.height -
    (atEnd ? valueExtent : padTop) -
    (side === "start" ? valueExtent : padTop)
  )
}

export type CategoryRoom = {
  widest: number
  across: number
  rotation: number
  extent: number
  labelWidth: number
  valueLength: number
}

export function categoryRoom(
  model: BarchartModel,
  size: Size,
  widest: number,
  options: BarOptions
): CategoryRoom {
  const vertical = model.orientation === "vertical"
  const { settings } = model.axis
  const across = categoryLength(
    vertical,
    settings,
    size,
    valueAxisExtent(settings, vertical ? valueAxisEstimate : axisThickness)
  )
  const rotation = vertical
    ? chooseRotation(model.categories.length, across, widest, options)
    : 0
  const extent =
    rotation === 0
      ? axisThickness
      : rotatedExtent(
          Math.min(widest, maxRotatedLabelWidth),
          rotation,
          labelHeight
        ) + rotatedPad
  const labelWidth = Math.min(
    Math.min(widest, maxLabelWidth) + axisGap,
    size.width * sidebarShare
  )
  const valueLength = vertical
    ? size.height - padTop - extent
    : size.width - labelWidth - padRight
  return { widest, across, rotation, extent, labelWidth, valueLength }
}

export function valueScale(model: BarchartModel, length: number) {
  const vertical = model.orientation === "vertical"
  const maxTicks = length / (vertical ? tickSpacing : horizontalTickSpacing)
  const { kind, logBase, linearThreshold } = model.scale
  if (kind === "log") {
    return {
      min: model.min,
      max: model.max,
      ticks: logTicks(model.min, model.max, logBase, maxTicks),
    }
  }
  if (kind === "symlog") {
    return {
      min: model.min,
      max: model.max,
      ticks: symlogTicks(model.min, model.max, linearThreshold, maxTicks),
    }
  }
  return axisTicks(model.min, model.max, maxTicks)
}

export type PlotInsets = {
  left: number
  right: number
  top: number
  bottom: number
  valueExtent: number
}

export function plotInsets(
  model: BarchartModel,
  room: CategoryRoom,
  widestValue: number
): PlotInsets {
  const { settings } = model.axis
  const vertical = model.orientation === "vertical"
  const valueExtent = valueAxisExtent(
    settings,
    vertical ? widestValue + axisGap : axisThickness
  )
  const atStart = settings.side === "start"
  const atEnd = settings.side === "end"
  if (!vertical) {
    return {
      left: room.labelWidth,
      right: padRight,
      top: atEnd ? valueExtent : padTop,
      bottom: atStart ? valueExtent : padTop,
      valueExtent,
    }
  }
  const overhang = rotatedOverhang(
    Math.min(room.widest, maxRotatedLabelWidth),
    room.rotation,
    room.across / Math.max(1, model.categories.length)
  )
  return {
    left: Math.max(
      atStart ? valueExtent : padSide,
      room.rotation > 0 ? overhang : 0
    ),
    right: Math.max(
      atEnd ? valueExtent : padRight,
      room.rotation < 0 ? overhang : 0
    ),
    top: padTop,
    bottom: room.extent,
    valueExtent,
  }
}
