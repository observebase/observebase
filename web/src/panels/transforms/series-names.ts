import type { WireFrame } from "@/dashboards/queries"
import { isPanelQuery, queryRef, type DataPanel, type PanelQuery } from "@/spec"

import { qualifyCollidingLabels } from "../frames"
import {
  numberFieldCount,
  type PreparedField,
  type PreparedFrame,
} from "./names"

export type DatasourceTypeOf = (uid: string) => string | undefined

type Labels = Record<string, string>
type WireField = WireFrame["fields"][number]
type Kind = "prometheus" | "sql"

type Context = {
  frameNamesDiffer: boolean
  singleLabel: string | null
}

type Source = {
  frame: WireFrame
  query: PanelQuery | undefined
  named: boolean
  kind: Kind
}

type GrafanaField = {
  labels: Labels | undefined
  frame: string | undefined
}

const goEscapes: Record<string, string> = {
  "\\": "\\\\",
  '"': '\\"',
  "\u0007": "\\a",
  "\b": "\\b",
  "\f": "\\f",
  "\n": "\\n",
  "\r": "\\r",
  "\t": "\\t",
  "\v": "\\v",
}

function goQuote(value: string): string {
  let out = ""
  for (const char of value) {
    const code = char.codePointAt(0) ?? 0
    if (goEscapes[char]) out += goEscapes[char]
    else if (code < 0x20 || code === 0x7f) {
      out += `\\x${code.toString(16).padStart(2, "0")}`
    } else out += char
  }
  return `"${out}"`
}

function byKey([a]: [string, string], [b]: [string, string]): number {
  return a < b ? -1 : a > b ? 1 : 0
}

function formatLabels(labels: Labels): string {
  const entries = Object.entries(labels).sort(byKey)
  if (entries.length === 0) return ""
  return `{${entries.map(([key, value]) => `${key}="${value}"`).join(", ")}}`
}

function metricNameFromLabels(labels: Labels): string {
  const name = Object.hasOwn(labels, "__name__") ? labels.__name__ : undefined
  const pairs = Object.entries(labels)
    .filter(([key]) => key !== "__name__")
    .map(([key, value]) => `${key}=${goQuote(value)}`)
    .sort()
  if (pairs.length === 0) return name ?? "{}"
  return `${name ?? ""}{${pairs.join(", ")}}`
}

function renderLegend(template: string, labels: Labels): string {
  return template.replace(/\{\{\s*(.+?)\s*\}\}/g, (_match, key: string) => {
    const label = key.trim()
    return Object.hasOwn(labels, label) ? (labels[label] ?? "") : ""
  })
}

function prometheusLabels(frame: WireFrame): Labels {
  return {
    ...frame.labels,
    ...(frame.name !== undefined ? { __name__: frame.name } : {}),
  }
}

function inferKind(frame: WireFrame): Kind {
  const [first, second] = frame.fields
  const isPrometheusShape =
    frame.fields.length === 2 &&
    first?.type === "time" &&
    second?.name === "Value"
  return frame.name !== undefined || isPrometheusShape ? "prometheus" : "sql"
}

function queryOf(
  panel: DataPanel,
  frame: Pick<WireFrame, "ref">
): PanelQuery | undefined {
  const found = panel.queries.find(
    (candidate, index) => queryRef(candidate, index) === frame.ref
  )
  return found && isPanelQuery(found) ? found : undefined
}

function resolveSource(
  panel: DataPanel,
  frame: WireFrame,
  datasourceTypeOf: DatasourceTypeOf | undefined
): Source {
  const query = queryOf(panel, frame)
  const type = datasourceTypeOf?.(query?.datasource ?? panel.datasource ?? "")
  const kind =
    type === undefined
      ? inferKind(frame)
      : type === "prometheus"
        ? "prometheus"
        : "sql"
  const named = query?.format !== "table" && query?.format !== "logs"
  return { frame, query, named, kind }
}

function frameLabels({ frame, kind }: Source): Labels | undefined {
  return kind === "prometheus" ? prometheusLabels(frame) : frame.labels
}

function frameName({ frame, kind }: Source): string | undefined {
  return kind === "prometheus" ? undefined : frame.ref
}

function contextOf(sources: Source[]): Context {
  const named = sources.filter((source) => source.named)
  const frameNamesDiffer = named.some((source, index) => {
    const previous = named[index - 1]
    return previous !== undefined && frameName(previous) !== frameName(source)
  })
  let singleLabel: string | null = null
  let conflicting = false
  for (const source of named) {
    if (source.frame.fields.every((field) => field.type === "time")) continue
    for (const key of Object.keys(frameLabels(source) ?? {})) {
      if (singleLabel === null) singleLabel = key
      else if (singleLabel !== key) conflicting = true
    }
  }
  return { frameNamesDiffer, singleLabel: conflicting ? null : singleLabel }
}

function uniqueName(
  name: string,
  frame: WireFrame,
  field: WireField,
  fieldIndex: number
): string {
  if (name !== field.name) return name
  const sameName = frame.fields.filter((other) => other.name === name)
  if (sameName.length < 2) return name
  const before = frame.fields
    .slice(0, fieldIndex)
    .filter((other) => other.name === name).length
  return `${name} ${before + 1}`
}

function generic(
  fieldName: string,
  grafana: GrafanaField,
  context: Context,
  frame: WireFrame,
  field: WireField,
  fieldIndex: number
): string {
  const parts: string[] = []
  let framePushed = false
  if (context.frameNamesDiffer && grafana.frame) {
    parts.push(grafana.frame)
    framePushed = true
  }
  if (fieldName !== "Value") parts.push(fieldName)
  let labelsPushed = false
  const labels = grafana.labels ?? {}
  if (Object.keys(labels).length > 0) {
    const text =
      context.singleLabel === null
        ? formatLabels(labels)
        : (labels[context.singleLabel] ?? "")
    if (text !== "") {
      parts.push(text)
      labelsPushed = true
    }
  }
  if (!framePushed && !labelsPushed && fieldName === "Value" && grafana.frame) {
    parts.push(grafana.frame)
  }
  const name = parts.join(" ") || fieldName || "Value"
  return uniqueName(name, frame, field, fieldIndex)
}

function legendText(source: Source, field: WireField) {
  const legend = source.query?.legend
  if (!legend || legend === "__auto") return ""
  const rendered = renderLegend(legend, prometheusLabels(source.frame))
  return rendered !== "" &&
    source.kind === "sql" &&
    numberFieldCount(source.frame) > 1
    ? `${rendered} ${field.name}`
    : rendered
}

export function legendSeriesName(
  panel: DataPanel,
  frame: WireFrame,
  field: WireField,
  datasourceTypeOf?: DatasourceTypeOf
): string | undefined {
  const text = legendText(resolveSource(panel, frame, datasourceTypeOf), field)
  return text === "" ? undefined : text
}

function prometheusName(
  source: Source,
  context: Context,
  field: WireField,
  fieldIndex: number
): string {
  const { frame, query } = source
  const labels = prometheusLabels(frame)
  const legend = query?.legend
  let displayName: string
  if (legend === "__auto") {
    displayName =
      Object.keys(labels).length > 0 ? "" : metricNameFromLabels(labels)
  } else if (legend) {
    displayName = legendText(source, field)
  } else {
    displayName = metricNameFromLabels(labels)
  }
  if (displayName === "{}") displayName = query?.query ?? ""
  if (displayName !== "") return displayName
  const fieldName = legend === "__auto" ? "Value" : (frame.name ?? "Value")
  return generic(
    fieldName,
    { labels, frame: undefined },
    context,
    frame,
    field,
    fieldIndex
  )
}

function sqlName(
  source: Source,
  context: Context,
  field: WireField,
  fieldIndex: number
): string {
  const { frame } = source
  const rendered = legendText(source, field)
  if (rendered !== "") return rendered
  return generic(
    field.name,
    { labels: frame.labels, frame: frame.ref },
    context,
    frame,
    field,
    fieldIndex
  )
}

function stampField(
  source: Source,
  context: Context,
  field: PreparedField,
  fieldIndex: number
): PreparedField {
  if (field.type !== "number") return field
  const seriesName =
    source.kind === "prometheus"
      ? prometheusName(source, context, field, fieldIndex)
      : sqlName(source, context, field, fieldIndex)
  return { ...field, seriesName }
}

export function stampSeriesNames(
  panel: DataPanel,
  frames: WireFrame[],
  datasourceTypeOf?: DatasourceTypeOf
): PreparedFrame[] {
  const sources = frames.map((frame) =>
    resolveSource(panel, frame, datasourceTypeOf)
  )
  const context = contextOf(sources)
  return sources.map((source) => ({
    ...source.frame,
    fields: source.named
      ? source.frame.fields.map((field, index) =>
          stampField(source, context, field, index)
        )
      : [...source.frame.fields],
  }))
}

export type NamedSeries = {
  frame: PreparedFrame
  field: PreparedField
  name: string
}

const noLabel = "<no label>"
const nameKey = "__name__"

function labelOrder(series: readonly NamedSeries[]): string[] {
  const keys = new Set<string>()
  for (const { frame } of series) {
    for (const key of Object.keys(frame.labels ?? {})) {
      if (key !== nameKey) keys.add(key)
    }
  }
  return [nameKey, ...keys]
}

function labelValue(frame: PreparedFrame, key: string): string {
  return key === nameKey ? (frame.name ?? "") : (frame.labels?.[key] ?? "")
}

function namedByDefault(panel: DataPanel, { frame, name }: NamedSeries) {
  return (
    !queryOf(panel, frame)?.legend &&
    name === metricNameFromLabels(prometheusLabels(frame))
  )
}

export function displayLabels(
  panel: DataPanel,
  series: readonly NamedSeries[]
): string[] {
  const head = series[0]
  if (series.length < 2 || head === undefined) {
    return series.map(({ name }) => name)
  }
  const differing = labelOrder(series).filter((key) =>
    series.some(
      ({ frame }) => labelValue(frame, key) !== labelValue(head.frame, key)
    )
  )
  const labelled = series.map((item) => {
    if (differing.length === 0 || !namedByDefault(panel, item)) {
      return { ref: item.frame.ref, label: item.name }
    }
    const values = differing
      .map((key) => labelValue(item.frame, key))
      .filter((value) => value !== "")
    const text = values.join(" ") || noLabel
    const label =
      numberFieldCount(item.frame) > 1 ? `${text} ${item.field.name}` : text
    return { ref: item.frame.ref, label }
  })
  return qualifyCollidingLabels(labelled).map(({ label }) => label)
}
