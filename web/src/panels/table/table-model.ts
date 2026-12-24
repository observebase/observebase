import { zonedTimeValue } from "@/lib/time"
import { decimalsByUnit } from "@/lib/units"
import type { Reducer } from "@/spec"

import { fieldActions, type FieldAction } from "../actions/field-actions"
import {
  displayValue,
  effectiveColorMode,
  fieldRange,
  gaugeFraction,
  gaugeRange,
  isDataLink,
  resolveLink,
  type DisplayOptions,
  type FieldConfig,
  type FieldResolver,
  type LinkScope,
  type ResolvedLink,
} from "../field-config"
import type { ColumnType } from "../frames"
import { isCountReducer, isReducer, reduce, reducerLabel } from "../reducers"
import type { ThresholdLevel } from "../thresholds"
import type { PreparedField, PreparedFrame } from "../transforms"
import {
  cellSpecOf,
  lastNumber,
  numberSeries,
  usesFixedColor,
  type CellSpec,
} from "./cells/cell-model"
import type { SparkOptions } from "./cells/sparkline-shape"
import { isRecord } from "@/lib/parse"

type ColumnSource = { frame: PreparedFrame; field: PreparedField }

export type TableColumn = {
  key: string
  label: string
  type: ColumnType
  config: FieldConfig
  source: ColumnSource
  decimals: Map<string | undefined, number | undefined>
  range: Pick<DisplayOptions, "fieldMin" | "fieldMax">
  zone: string | undefined
}

type RowAt = { frame: PreparedFrame; index: number }
type RowSource = {
  frame: PreparedFrame
  fields: Record<string, PreparedField>
}
export type NestedRows = { frame: PreparedFrame; headers: boolean }
export type TableRow = {
  key: string
  values: Record<string, unknown>
  at: RowAt
  source: RowSource
  nested: NestedRows | null
}
export type FooterRow = { label: string; cells: (string | null)[] }
export type TableModel = {
  columns: TableColumn[]
  rows: TableRow[]
}

export type Cell = { text: string } & (
  | { color: null; level: null; word: "" }
  | { color: string; level: "base"; word: "" }
  | {
      color: string
      level: Exclude<ThresholdLevel, "base">
      word: string
    }
)

type Draft = {
  key: string
  name: string
  type: ColumnType
  source: ColumnSource
  feeders: ColumnSource[]
  headFromConfig: boolean
}

type Built = { drafts: Draft[]; rows: TableRow[] }

const refKey = "query:ref"

function stringField(name: string, values: unknown[] = []): PreparedField {
  return { name, type: "string", values }
}

function isFrame(value: unknown): value is PreparedFrame {
  return isRecord(value) && Array.isArray(value.fields)
}

function nestedAt(frame: PreparedFrame, index: number): NestedRows | null {
  const field = frame.fields.find((candidate) => candidate.nested)
  const value = field?.values[index]
  return field?.nested && isFrame(value)
    ? { frame: value, headers: field.nested.headers }
    : null
}

function hasLabels(frame: PreparedFrame): boolean {
  return Object.keys(frame.labels ?? {}).length > 0
}

function lastValue(field: PreparedField): unknown {
  if (field.type === "number") return reduce(field.values, "lastNotNull")
  return field.values.findLast((value) => value !== null && value !== undefined)
}

function unlabeledTable(frames: PreparedFrame[]): Built {
  const head = frames[0]
  const withRef =
    head !== undefined && new Set(frames.map((frame) => frame.ref)).size > 1
  const drafts: Draft[] = withRef
    ? [
        {
          key: refKey,
          name: "Query",
          type: "string",
          source: { frame: head, field: stringField("Query") },
          headFromConfig: false,
          feeders: frames.map((frame) => ({
            frame,
            field: stringField("Query"),
          })),
        },
      ]
    : []
  const byKey = new Map(drafts.map((draft) => [draft.key, draft]))
  const rows: TableRow[] = []
  frames.forEach((frame, frameIndex) => {
    const used = new Set<string>()
    const sourceFields: Record<string, PreparedField> = {}
    const shown = frame.fields.filter((field) => !field.nested)
    const keys = shown.map((field, index) => {
      let key = `field:${field.name}`
      if (used.has(key)) key = `${key}#${index}`
      used.add(key)
      sourceFields[key] = field
      let draft = byKey.get(key)
      if (!draft) {
        draft = {
          key,
          name: field.name,
          type: field.type,
          source: { frame, field },
          headFromConfig: true,
          feeders: [],
        }
        byKey.set(key, draft)
        drafts.push(draft)
      }
      draft.feeders.push({ frame, field })
      return key
    })
    const count = Math.max(0, ...frame.fields.map((f) => f.values.length))
    for (let index = 0; index < count; index++) {
      const values: Record<string, unknown> = withRef
        ? { [refKey]: frame.ref }
        : {}
      shown.forEach((field, at) => {
        const key = keys[at]
        if (key !== undefined) values[key] = field.values[index] ?? null
      })
      rows.push({
        key: `${frameIndex}:${index}`,
        values,
        at: { frame, index },
        source: { frame, fields: sourceFields },
        nested: nestedAt(frame, index),
      })
    }
  })
  for (const row of rows) {
    for (const draft of drafts) row.values[draft.key] ??= null
  }
  return { drafts, rows }
}

function labeledTable(frames: PreparedFrame[]): Built {
  const firstWith = new Map<string, PreparedFrame>()
  for (const frame of frames) {
    for (const key of Object.keys(frame.labels ?? {})) {
      if (!firstWith.has(key)) firstWith.set(key, frame)
    }
  }
  const labelled = [...firstWith].sort(([a], [b]) => (a < b ? -1 : 1))
  const labelNames = labelled.map(([key]) => key)
  const drafts: Draft[] = labelled.map(([key, frame]) => ({
    key: `label:${key}`,
    name: key,
    type: "string",
    source: { frame, field: stringField(key) },
    headFromConfig: false,
    feeders: frames
      .filter((candidate) => Object.hasOwn(candidate.labels ?? {}, key))
      .map((candidate) => ({ frame: candidate, field: stringField(key) })),
  }))
  const valueDrafts = new Map<string, Draft>()
  for (const frame of frames) {
    for (const field of frame.fields) {
      if (field.type === "time" || field.nested) continue
      let draft = valueDrafts.get(field.name)
      if (!draft) {
        draft = {
          key: `field:${field.name}`,
          name: field.name,
          type: field.type,
          source: { frame, field },
          headFromConfig: true,
          feeders: [],
        }
        valueDrafts.set(field.name, draft)
        drafts.push(draft)
      }
      draft.feeders.push({ frame, field })
    }
  }
  const rows = frames.map((frame, frameIndex): TableRow => {
    const values: Record<string, unknown> = {}
    const rowFields: PreparedField[] = []
    const sourceFields: Record<string, PreparedField> = {}
    for (const key of labelNames) {
      const value = frame.labels?.[key] ?? null
      values[`label:${key}`] = value
      rowFields.push(stringField(key, [value]))
    }
    for (const field of frame.fields) {
      if (field.type === "time" || field.nested) continue
      const value = lastValue(field) ?? null
      values[`field:${field.name}`] = value
      sourceFields[`field:${field.name}`] = field
      rowFields.push({ ...field, values: [value] })
    }
    for (const draft of drafts) values[draft.key] ??= null
    return {
      key: String(frameIndex),
      values,
      at: { frame: { ...frame, fields: rowFields }, index: 0 },
      source: { frame, fields: sourceFields },
      nested: null,
    }
  })
  return { drafts, rows }
}

function isColored(config: FieldConfig): boolean {
  return (
    (config.thresholds?.length ?? 0) > 0 ||
    effectiveColorMode(config) === "scheme" ||
    config.mappings.some((mapping) => mapping.color !== undefined)
  )
}

function configAt(
  fields: FieldResolver,
  column: Pick<TableColumn, "key" | "config">,
  row: TableRow
): FieldConfig {
  const field = row.source.fields[column.key]
  return field ? fields.configFor(row.source.frame, field) : column.config
}

function rangeOf(
  field: PreparedField,
  values: unknown[]
): TableColumn["range"] {
  const { min, max } = fieldRange({ ...field, values })
  return {
    ...(min === undefined ? {} : { fieldMin: min }),
    ...(max === undefined ? {} : { fieldMax: max }),
  }
}

function isShown(
  { frame, field }: ColumnSource,
  fields: FieldResolver
): boolean {
  return !fields.configFor(frame, field).hidden
}

function headerOf(draft: Draft, fields: FieldResolver): string {
  if (!draft.headFromConfig) return draft.name
  const names = new Set(
    draft.feeders
      .filter((feeder) => isShown(feeder, fields))
      .map(({ frame, field }) =>
        fields.configFor(frame, field).displayName === undefined
          ? (field.headedBySeriesName && field.seriesName) || field.name
          : fields.displayName(frame, field)
      )
  )
  const [only] = names
  return names.size === 1 && only !== undefined ? only : draft.name
}

function shownSource(
  draft: Draft,
  fields: FieldResolver
): ColumnSource | undefined {
  return draft.feeders.find((feeder) => isShown(feeder, fields))
}

function columnDecimals(
  fields: FieldResolver,
  column: TableColumn,
  rows: TableRow[]
): TableColumn["decimals"] {
  return decimalsByUnit(
    rows.map((row) => {
      const config = configAt(fields, column, row)
      const value = row.values[column.key]
      return { ...config, value: typeof value === "number" ? value : null }
    })
  )
}

function optionsAt(column: TableColumn, config: FieldConfig): DisplayOptions {
  const decimals = column.decimals.get(config.unit)
  return { ...column.range, ...(decimals === undefined ? {} : { decimals }) }
}

function footerReducers(display: Record<string, unknown>): Reducer[] {
  const { footer } = display
  if (!Array.isArray(footer)) return []
  return footer.filter(isReducer)
}

function footerFieldNames(display: Record<string, unknown>): string[] {
  const { footerFields } = display
  if (!Array.isArray(footerFields)) return []
  return footerFields.filter((name) => typeof name === "string")
}

function footerText(
  column: TableColumn,
  values: unknown[],
  reducer: Reducer
): string {
  const reduced = reduce(values, reducer)
  if (isCountReducer(reducer)) {
    const counted: FieldConfig = { ...column.config, mappings: [], decimals: 0 }
    delete counted.unit
    return displayValue(reduced, counted).text
  }
  return displayValue(reduced, column.config, optionsAt(column, column.config))
    .text
}

export function footerRows(
  columns: TableColumn[],
  rows: TableRow[],
  display: Record<string, unknown>
): FooterRow[] {
  const named = footerFieldNames(display)
  const covered = (column: TableColumn) =>
    named.length === 0 ||
    named.includes(column.label) ||
    named.includes(column.source.field.name)
  const values = columns.map((column) =>
    rows.map((row) => row.values[column.key])
  )
  const out = footerReducers(display).map((reducer) => ({
    label: reducerLabel(reducer),
    cells: columns.map((column, index) =>
      column.type === "number" &&
      covered(column) &&
      (column.decimals.size <= 1 || isCountReducer(reducer))
        ? footerText(column, values[index] ?? [], reducer)
        : null
    ),
  }))
  if (display.footerCountRows === true) {
    out.push({
      label: "Rows",
      cells: columns.map((_, index) =>
        index === 0 ? rows.length.toLocaleString("en") : null
      ),
    })
  }
  return out
}

export function tableModel(
  frames: PreparedFrame[],
  fields: FieldResolver,
  zone: string | undefined
): TableModel {
  const { drafts, rows } =
    frames.length > 0 && !frames.some(hasLabels)
      ? unlabeledTable(frames)
      : labeledTable(frames)
  const columns: TableColumn[] = []
  for (const draft of drafts) {
    const source = shownSource(draft, fields)
    if (!source) continue
    const { frame, field } = source
    const config = fields.configFor(frame, field)
    const values = rows.map((row) => row.values[draft.key])
    const column: TableColumn = {
      key: draft.key,
      label: headerOf(draft, fields),
      type: draft.type,
      config,
      source,
      decimals: new Map(),
      range: rangeOf(field, values),
      zone,
    }
    if (draft.type === "number") {
      column.decimals = columnDecimals(fields, column, rows)
    }
    columns.push(column)
  }
  return { columns, rows }
}

export function selectFrames(
  frames: PreparedFrame[],
  frameIndex: unknown
): PreparedFrame[] {
  if (typeof frameIndex !== "number" || frames.length < 2) return frames
  const last = frames.length - 1
  const chosen = frames[Math.min(Math.max(0, Math.floor(frameIndex)), last)]
  return chosen === undefined ? frames : [chosen]
}

function tooltipTextAt(
  fields: FieldResolver,
  row: TableRow,
  name: string,
  zone: string | undefined
): string | null {
  const { frame, index } = row.at
  const candidates = frame.fields.filter((field) => !field.nested)
  const field =
    candidates.find((candidate) => candidate.name === name) ??
    candidates.find(
      (candidate) => fields.displayName(frame, candidate) === name
    )
  const value = field?.values[index]
  if (!field || value === null || value === undefined) return null
  if (field.type === "time" && typeof value === "number") {
    return zonedTimeValue(String(value), zone)
  }
  if (typeof value === "object") return JSON.stringify(value)
  return displayValue(value, fields.configFor(frame, field)).text
}

export type CellTooltip = {
  text: string
  placement: FieldConfig["tooltipPlacement"]
}

export function cellTooltipAt(
  fields: FieldResolver,
  column: TableColumn,
  row: TableRow
): CellTooltip | null {
  const { tooltipField, tooltipPlacement } = configAt(fields, column, row)
  if (tooltipField === undefined) return null
  const text = tooltipTextAt(fields, row, tooltipField, column.zone)
  return text === null ? null : { text, placement: tooltipPlacement }
}

const plain: Cell = { text: "", color: null, level: null, word: "" }

export function cellSpecAt(
  fields: FieldResolver,
  column: TableColumn,
  row: TableRow
): CellSpec {
  return cellSpecOf(configAt(fields, column, row).cell)
}

export function cellOf(
  fields: FieldResolver,
  column: TableColumn,
  row: TableRow
): Cell {
  const config = configAt(fields, column, row)
  const spec = cellSpecOf(config.cell)
  let value = row.values[column.key]
  if (spec.type === "sparkline") {
    const series = numberSeries(value)
    if (series) value = lastNumber(series)
  }
  if (column.type === "time" && typeof value === "number") {
    return { ...plain, text: zonedTimeValue(String(value), column.zone) }
  }
  if (typeof value === "object" && value !== null) {
    return { ...plain, text: JSON.stringify(value) }
  }
  const shown = displayValue(value, config, optionsAt(column, config))
  const colored =
    isColored(config) ||
    (config.color !== undefined && usesFixedColor(spec.type))
  if (!colored || shown.color === null) {
    return { ...plain, text: shown.text }
  }
  const { threshold } = shown
  if (threshold.level !== "base" && threshold.color === shown.color) {
    return {
      text: shown.text,
      color: shown.color,
      level: threshold.level,
      word: threshold.label,
    }
  }
  return { text: shown.text, color: shown.color, level: "base", word: "" }
}

export function gaugeFractionAt(
  fields: FieldResolver,
  column: TableColumn,
  row: TableRow
): { fraction: number; min: number; max: number; value: number | null } {
  const config = configAt(fields, column, row)
  const raw = row.values[column.key]
  const value = typeof raw === "number" && Number.isFinite(raw) ? raw : null
  const { fieldMin, fieldMax } = column.range
  const range = gaugeRange(config, {
    ...(fieldMin === undefined ? {} : { min: fieldMin }),
    ...(fieldMax === undefined ? {} : { max: fieldMax }),
  })
  return { ...range, value, fraction: gaugeFraction(value, range) }
}

export function sparklineAt(
  fields: FieldResolver,
  column: TableColumn,
  row: TableRow
): { values: (number | null)[]; options: SparkOptions } | null {
  const values = numberSeries(row.values[column.key])
  if (!values) return null
  const config = configAt(fields, column, row)
  return {
    values,
    options: {
      style: config.style,
      interpolation: config.lineInterpolation,
      lineWidth: config.lineWidth,
      fill: config.fill,
      points: config.points,
      pointSize: config.pointSize,
      spanNulls: config.spanNulls,
      min: config.min,
      max: config.max,
      softMin: config.axisSoftMin,
      softMax: config.axisSoftMax,
    },
  }
}

export function rowFill(
  fields: FieldResolver,
  columns: TableColumn[],
  row: TableRow
): string | null {
  for (const column of columns) {
    const spec = cellSpecAt(fields, column, row)
    if (spec.type !== "background" || !spec.wholeRow) continue
    const { color } = cellOf(fields, column, row)
    if (color !== null) return color
  }
  return null
}

export function cellScope(
  fields: FieldResolver,
  column: TableColumn,
  row: TableRow,
  cell: Cell,
  scope: LinkScope
): LinkScope {
  const { frame } = row.source
  const field = row.source.fields[column.key] ?? column.source.field
  const out: LinkScope = {
    ...scope,
    row: row.at,
    seriesName: fields.seriesName(frame, field),
    fieldName: field.name,
    value: row.values[column.key],
    valueText: cell.text,
  }
  if (frame.labels === undefined) delete out.labels
  else out.labels = frame.labels
  return out
}

export function cellLinks(
  fields: FieldResolver,
  column: TableColumn,
  row: TableRow,
  cell: Cell,
  scope: LinkScope
): ResolvedLink[] {
  const links = configAt(fields, column, row).links.filter(isDataLink)
  if (links.length === 0) return []
  const full = cellScope(fields, column, row, cell, scope)
  return links.flatMap((link) => resolveLink(link, full) ?? [])
}

export function cellActions(
  fields: FieldResolver,
  column: TableColumn,
  row: TableRow,
  cell: Cell,
  scope: LinkScope
): FieldAction[] {
  const config = configAt(fields, column, row)
  if (config.actions.length === 0) return []
  return fieldActions(config, cellScope(fields, column, row, cell, scope))
}
