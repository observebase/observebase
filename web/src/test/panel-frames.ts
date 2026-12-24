import type { WireFrame } from "@/dashboards/queries"
import type { PreparedFrame } from "@/panels/transforms"
import type { DataPanel } from "@/spec"

type WireField = WireFrame["fields"][number]

export const t0 = Date.parse("2026-11-21T10:00:00Z")
export const minute = 60_000

export function times(count: number, step = minute, start = t0): number[] {
  return Array.from({ length: count }, (_, i) => start + i * step)
}

export function time(values: number[], name = "Time"): WireField {
  return { name, type: "time", values }
}

export function num(name: string, values: (number | null)[]): WireField {
  return { name, type: "number", values }
}

export function str(name: string, values: (string | null)[]): WireField {
  return { name, type: "string", values }
}

export function bool(name: string, values: (boolean | null)[]): WireField {
  return { name, type: "bool", values }
}

export function other(name: string, values: unknown[]): WireField {
  return { name, type: "other", values }
}

export function frame(
  fields: WireField[],
  extra: Partial<Omit<WireFrame, "fields">> = {}
): WireFrame {
  return { ref: "A", ...extra, fields }
}

export function series(
  labels: Record<string, string>,
  values: (number | null)[],
  extra: Partial<Omit<WireFrame, "fields" | "labels">> = {}
): WireFrame {
  return frame([time(times(values.length)), num("Value", values)], {
    labels,
    ...extra,
  })
}

export function dataPanel(
  type: DataPanel["type"],
  extra: Partial<DataPanel> = {}
): DataPanel {
  return {
    id: "p1",
    title: "Panel",
    gridPos: { x: 0, y: 0, w: 12, h: 8 },
    type,
    datasource: "ds",
    queries: [{ query: "q" }],
    ...extra,
  }
}

export function columns(
  frames: readonly PreparedFrame[]
): Record<string, unknown[]>[] {
  return frames.map((f) =>
    Object.fromEntries(f.fields.map((field) => [field.name, field.values]))
  )
}
