import { styleForSlot } from "../colors"
import { displayValue, fieldRange, type FieldResolver } from "../field-config"
import { seriesKey, uniqueKey } from "../frames"
import { isNumber } from "../reducers"
import {
  insertNullsThresholdMs,
  queryIntervalMs,
  type QueryIntervals,
} from "../timeseries/gaps"
import type { PreparedField, PreparedFrame } from "../transforms"
import { borderWidth, segmentOpacity } from "./timeline-layout"

export type TimeRange = { from: number; to: number }

export type Segment = {
  from: number
  to: number
  text: string
  color: string
  value: number | null
}

export type TimelineRow = {
  key: string
  name: string
  segments: Segment[]
  opacity: number
  border: number
  hideInTooltip: boolean
}

type TimelineState = { text: string; color: string }

export type TimelineModel = { rows: TimelineRow[]; states: TimelineState[] }

type Sample = {
  at: number
  text: string | null
  color: string | null
  value: number | null
}

type RawSegment = Omit<Segment, "color"> & { color: string | null }

type RawRow = Omit<TimelineRow, "segments"> & { segments: RawSegment[] }

function mergeValuesOf(display: Record<string, unknown>): boolean {
  return display.mergeValues !== false
}

function isShown(field: PreparedField): boolean {
  return (
    field.type === "number" || field.type === "string" || field.type === "bool"
  )
}

function samplesOf(
  frame: PreparedFrame,
  field: PreparedField,
  fields: FieldResolver
): Sample[] | null {
  const time = frame.fields.find((candidate) => candidate.type === "time")
  if (!time) return null
  const config = fields.configFor(frame, field)
  const range = fieldRange(field)
  const samples: Sample[] = []
  time.values.forEach((at, index) => {
    if (!isNumber(at)) return
    const value = field.values[index]
    if (value === null || value === undefined) {
      samples.push({ at, text: null, color: null, value: null })
      return
    }
    const shown = displayValue(value, config, {
      ...(range.min === undefined ? {} : { fieldMin: range.min }),
      ...(range.max === undefined ? {} : { fieldMax: range.max }),
    })
    samples.push({
      at,
      text: shown.text,
      color: shown.color,
      value: isNumber(value) ? value : null,
    })
  })
  return samples.sort((a, b) => a.at - b.at)
}

function breakLongGaps(
  samples: Sample[],
  thresholdMs: number | undefined
): Sample[] {
  if (thresholdMs === undefined) return samples
  return samples.flatMap((sample, index) => {
    const next = samples[index + 1]
    if (sample.text === null || !next || next.at - sample.at <= thresholdMs) {
      return [sample]
    }
    return [
      sample,
      { at: sample.at + thresholdMs, text: null, color: null, value: null },
    ]
  })
}

function joinNulls(samples: Sample[], spanNulls: boolean | number): Sample[] {
  if (spanNulls === false) return samples
  const kept: Sample[] = []
  let previous: Sample | null = null
  let gap: Sample[] = []
  for (const sample of samples) {
    if (sample.text === null) {
      gap.push(sample)
      continue
    }
    const joined =
      previous !== null &&
      (spanNulls === true || sample.at - previous.at <= spanNulls)
    if (gap.length > 0 && !joined) kept.push(...gap)
    gap = []
    kept.push(sample)
    previous = sample
  }
  return [...kept, ...gap]
}

function segmentsOf(
  samples: Sample[],
  range: TimeRange,
  merge: boolean
): RawSegment[] {
  const segments: RawSegment[] = []
  let open: RawSegment | null = null
  samples.forEach((sample, index) => {
    const from = Math.max(sample.at, range.from)
    const to = Math.min(samples[index + 1]?.at ?? range.to, range.to)
    if (sample.text === null || to <= from) {
      open = null
      return
    }
    if (merge && open && open.text === sample.text && open.to === from) {
      open.to = to
      return
    }
    open = {
      from,
      to,
      text: sample.text,
      color: sample.color,
      value: sample.value,
    }
    segments.push(open)
  })
  return segments
}

export function timelineModel(
  frames: PreparedFrame[],
  fields: FieldResolver,
  display: Record<string, unknown>,
  range: TimeRange,
  intervals: QueryIntervals,
  cells = false
): TimelineModel {
  const merge = !cells && mergeValuesOf(display)
  const seen = new Map<string, number>()
  const raw: RawRow[] = []
  for (const frame of frames) {
    for (const field of frame.fields) {
      const config = fields.configFor(frame, field)
      if (!isShown(field) || config.hidden) continue
      const samples = samplesOf(frame, field, fields)
      if (!samples) continue
      raw.push({
        key: uniqueKey(seen, seriesKey(frame, field.name)),
        name: fields.displayName(frame, field),
        segments: segmentsOf(
          joinNulls(
            breakLongGaps(
              samples,
              insertNullsThresholdMs(
                config.insertNulls,
                queryIntervalMs(intervals, frame.ref)
              )
            ),
            config.spanNulls
          ),
          range,
          merge
        ),
        opacity: segmentOpacity(
          fields.isSet(frame, field, "fill") ? config.fill : undefined
        ),
        border: borderWidth(
          fields.isSet(frame, field, "lineWidth") ? config.lineWidth : undefined
        ),
        hideInTooltip: config.hideInTooltip,
      })
    }
  }
  const slots = new Map<string, number>()
  for (const { segments } of raw) {
    for (const { text } of segments) {
      if (!slots.has(text)) slots.set(text, slots.size)
    }
  }
  const palette = (text: string) => styleForSlot(slots.get(text) ?? 0).color
  const states = new Map<string, TimelineState>()
  const rows = raw.map(({ segments, ...row }) => ({
    ...row,
    segments: segments.map((segment) => {
      const color = segment.color ?? palette(segment.text)
      if (!states.has(segment.text)) {
        states.set(segment.text, { text: segment.text, color })
      }
      return { ...segment, color }
    }),
  }))
  return { rows, states: [...states.values()] }
}

export function withoutStates(
  model: TimelineModel,
  hidden: ReadonlySet<string>
): TimelineModel {
  if (hidden.size === 0) return model
  return {
    states: model.states,
    rows: model.rows.map((row) => ({
      ...row,
      segments: row.segments.filter(({ text }) => !hidden.has(text)),
    })),
  }
}

export function segmentAt(segments: Segment[], at: number): Segment | null {
  let low = 0
  let high = segments.length - 1
  while (low <= high) {
    const middle = (low + high) >> 1
    const segment = segments[middle]
    if (segment === undefined) return null
    if (at < segment.from) high = middle - 1
    else if (at >= segment.to) low = middle + 1
    else return segment
  }
  return null
}
