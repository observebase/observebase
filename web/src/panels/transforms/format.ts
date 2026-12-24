import { isPanelQuery, queryRef, type DataPanel } from "@/spec"

import { qualifyCollidingLabels, uniqueKey } from "../frames"
import {
  carriedProps,
  copyFrame,
  rowCount,
  type PreparedField,
  type PreparedFrame,
} from "./names"
import { legendSeriesName, type DatasourceTypeOf } from "./series-names"

const nameKey = "__name__"

function firstTime(frame: PreparedFrame): PreparedField | undefined {
  return frame.fields.find((field) => field.type === "time")
}

export function flattenFrames(
  frames: readonly [PreparedFrame, ...PreparedFrame[]]
): PreparedFrame {
  const only = frames.length === 1 ? frames[0] : undefined
  if (
    only &&
    Object.keys(only.labels ?? {}).length === 0 &&
    only.name === undefined
  ) {
    return copyFrame(only)
  }

  const sized = frames.map((frame) => ({
    frame,
    count: rowCount(frame),
    time: firstTime(frame),
  }))
  const fields: PreparedField[] = []
  const used = new Map<string, number>()

  if (sized.some(({ time }) => time !== undefined)) {
    uniqueKey(used, "Time")
    const values: unknown[] = []
    for (const { time, count } of sized) {
      for (let row = 0; row < count; row++) {
        values.push(time ? (time.values[row] ?? null) : null)
      }
    }
    fields.push({ name: "Time", type: "time", values })
  }

  const byName = sized.map(({ frame, count, time }) => {
    const named = new Map<string, PreparedField>()
    const local = new Map<string, number>()
    for (const field of frame.fields) {
      if (field !== time) named.set(uniqueKey(local, field.name), field)
    }
    return { named, count }
  })
  const types = new Map<string, PreparedField["type"]>()
  const sources = new Map<string, PreparedField[]>()
  for (const { named } of byName) {
    for (const [name, field] of named) {
      if (!types.has(name)) types.set(name, field.type)
      sources.set(name, [...(sources.get(name) ?? []), field])
    }
  }
  const columnNames = new Map(
    [...types.keys()].map((name) => [name, uniqueKey(used, name)])
  )
  const valueFields: PreparedField[] = []
  for (const [name, type] of types) {
    const values: unknown[] = []
    for (const { named, count } of byName) {
      const source = named.get(name)
      for (let row = 0; row < count; row++) {
        values.push(source ? (source.values[row] ?? null) : null)
      }
    }
    valueFields.push({
      name: columnNames.get(name) ?? name,
      type,
      values,
      ...carriedProps(sources.get(name) ?? []),
    })
  }

  const keys = new Set(
    frames.flatMap((frame) => Object.keys(frame.labels ?? {}))
  )
  if (frames.some((frame) => frame.name !== undefined)) keys.add(nameKey)
  for (const key of [...keys].sort()) {
    const values: unknown[] = []
    for (const { frame, count } of sized) {
      const value =
        key === nameKey
          ? (frame.name ?? frame.labels?.[nameKey] ?? null)
          : (frame.labels?.[key] ?? null)
      for (let row = 0; row < count; row++) values.push(value)
    }
    fields.push({ name: uniqueKey(used, key), type: "string", values })
  }

  fields.push(...valueFields)

  return { ref: frames[0].ref, fields }
}

function legendName(
  panel: DataPanel,
  frames: PreparedFrame[],
  datasourceTypeOf: DatasourceTypeOf | undefined
): string | undefined {
  const names = new Set(
    frames.map((frame) => {
      const field = frame.fields.find((candidate) => candidate.name === "Value")
      return field && legendSeriesName(panel, frame, field, datasourceTypeOf)
    })
  )
  const [only] = names
  return names.size === 1 ? only : undefined
}

function nameValues(
  frame: PreparedFrame,
  name: string,
  seriesName: string | undefined
): PreparedFrame {
  return {
    ...frame,
    fields: frame.fields.map((field) =>
      field.name === "Value"
        ? {
            ...field,
            name,
            ...(seriesName === undefined
              ? {}
              : { seriesName, headedBySeriesName: true as const }),
          }
        : field
    ),
  }
}

export function applyQueryFormats(
  panel: DataPanel,
  frames: PreparedFrame[],
  datasourceTypeOf?: DatasourceTypeOf
): PreparedFrame[] {
  const tableRefs = new Set(
    panel.queries.flatMap((query, index) =>
      isPanelQuery(query) && query.format === "table"
        ? [queryRef(query, index)]
        : []
    )
  )
  if (tableRefs.size === 0) return frames.map(copyFrame)

  const groups = new Map<string, PreparedFrame[]>()
  for (const frame of frames) {
    if (!tableRefs.has(frame.ref)) continue
    const group = groups.get(frame.ref) ?? []
    group.push(frame)
    groups.set(frame.ref, group)
  }
  const several = groups.size > 1

  const legends = qualifyCollidingLabels(
    [...groups].flatMap(([ref, group]) => {
      const label = legendName(panel, group, datasourceTypeOf)
      return label === undefined ? [] : [{ ref, label }]
    })
  )
  const legendOf = new Map(legends.map(({ ref, label }) => [ref, label]))

  const emitted = new Set<string>()
  const out: PreparedFrame[] = []
  for (const frame of frames) {
    const ref = frame.ref
    const [head, ...tail] = groups.get(ref) ?? []
    if (head === undefined) {
      out.push(copyFrame(frame))
      continue
    }
    if (emitted.has(ref)) continue
    emitted.add(ref)
    const table = flattenFrames([head, ...tail])
    out.push(
      nameValues(table, several ? `Value #${ref}` : "Value", legendOf.get(ref))
    )
  }
  return out
}
