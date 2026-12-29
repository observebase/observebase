import type { WireFrame } from "@/dashboards/queries"

export type WireField = WireFrame["fields"][number]
export type ColumnType = WireField["type"]

function placed(
  values: unknown[],
  indexes: readonly number[] | undefined,
  value: number
): void {
  for (const index of indexes ?? []) {
    if (Number.isInteger(index) && values[index] === null) values[index] = value
  }
}

function fieldWithNonFinite(field: WireField): WireField {
  const { entities, ...rest } = field
  if (entities === undefined) return field
  const values = [...rest.values]
  placed(values, entities.nan, Number.NaN)
  placed(values, entities.inf, Infinity)
  placed(values, entities.neg_inf, -Infinity)
  return { ...rest, values }
}

export function withNonFinite(frames: readonly WireFrame[]): WireFrame[] {
  return frames.map((frame) =>
    frame.fields.some((field) => field.entities !== undefined)
      ? { ...frame, fields: frame.fields.map(fieldWithNonFinite) }
      : frame
  )
}

const legendToken = /\{\{\s*([^{}\s]+)\s*\}\}/g

function escapeLabelValue(value: string): string {
  return value.replaceAll("\\", "\\\\").replaceAll('"', '\\"')
}

export function seriesLabel(
  frame: WireFrame,
  field: WireField,
  legend: string | undefined,
  numberFieldCount: number
): string {
  let label: string
  if (legend) {
    label = legend.replace(legendToken, (_match, key: string) =>
      key === "__name__" ? (frame.name ?? "") : (frame.labels?.[key] ?? "")
    )
  } else {
    const keys = Object.keys(frame.labels ?? {}).sort()
    if (keys.length > 0) {
      const pairs = keys.map(
        (key) => `${key}="${escapeLabelValue(frame.labels?.[key] ?? "")}"`
      )
      label = `${frame.name ?? ""}{${pairs.join(", ")}}`
    } else if (frame.name !== undefined) {
      label = frame.name
    } else {
      return field.name
    }
  }
  return numberFieldCount > 1 ? `${label} ${field.name}` : label
}

export function qualifyCollidingLabels<
  T extends { ref: string; label: string },
>(series: T[]): T[] {
  const refsByLabel = new Map<string, Set<string>>()
  for (const { ref, label } of series) {
    const refs = refsByLabel.get(label) ?? new Set<string>()
    refs.add(ref)
    refsByLabel.set(label, refs)
  }
  return series.map((item) =>
    (refsByLabel.get(item.label)?.size ?? 0) > 1
      ? { ...item, label: `${item.ref}: ${item.label}` }
      : item
  )
}

export function seriesKey(frame: WireFrame, fieldName: string): string {
  const labels = Object.entries(frame.labels ?? {})
    .sort(([a], [b]) => (a < b ? -1 : a > b ? 1 : 0))
    .map(([key, value]) => `${key}=${value}`)
    .join(",")
  return `${frame.ref}:${frame.name ?? ""}{${labels}}#${fieldName}`
}

export function withUniqueKeys<T>(
  items: readonly T[],
  contentOf: (item: T) => string
): { key: string; item: T }[] {
  const seen = new Map<string, number>()
  return items.map((item) => ({ key: uniqueKey(seen, contentOf(item)), item }))
}

export function uniqueKey(seen: Map<string, number>, base: string): string {
  const count = seen.get(base) ?? 0
  if (count === 0) {
    seen.set(base, 1)
    return base
  }
  let next = count
  while (seen.has(`${base}#${next}`)) next++
  const name = `${base}#${next}`
  seen.set(base, next + 1)
  seen.set(name, 1)
  return name
}

export function hasData(frames: WireFrame[]): boolean {
  return frames.some((frame) =>
    frame.fields.some(
      (field) =>
        field.type !== "time" &&
        field.values.some((value) => value !== null && value !== undefined)
    )
  )
}
