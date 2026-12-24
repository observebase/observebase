import { withoutKeys } from "@/lib/without-keys"
import { queryRef, type PanelQuery } from "@/spec"

import type { TitleMaps } from "./diff-groups"

export type ValueBlock = {
  label?: string | undefined
  text: string
  options: string
  json?: true
  inWords?: true
}

const stringify: (
  value: unknown,
  replacer?: null,
  space?: number
) => string | undefined = JSON.stringify

function isQueryEntry(value: unknown): value is PanelQuery {
  if (typeof value !== "object" || value === null || Array.isArray(value)) {
    return false
  }
  const query = "query" in value ? value.query : undefined
  const ref = "ref" in value ? value.ref : undefined
  return (
    typeof query === "string" && (ref === undefined || typeof ref === "string")
  )
}

function queryEntries(field: string, value: unknown): PanelQuery[] | null {
  if (
    field === "queries" &&
    Array.isArray(value) &&
    value.length > 0 &&
    value.every(isQueryEntry)
  ) {
    return value
  }
  return null
}

const queryFieldPattern = /^queries\.([A-Za-z][A-Za-z0-9_]*)(?:\.(.+))?$/

function queryTarget(field: string): { ref: string; key?: string } | null {
  const match = queryFieldPattern.exec(field)
  if (match === null) return null
  const [, ref, key] = match
  if (ref === undefined) return null
  return key === undefined ? { ref } : { ref, key }
}

function queryChangeBlocks(field: string, value: unknown): ValueBlock[] | null {
  const target = queryTarget(field)
  if (target === null) return null
  const label = `Query ${target.ref}`
  if (target.key === undefined && isQueryEntry(value)) {
    return [{ label, text: value.query, options: queryOptions(value) }]
  }
  if (target.key === "query" && typeof value === "string") {
    return [{ label, text: value, options: "" }]
  }
  return null
}

function scalar(value: unknown): string {
  return typeof value === "string" ? value : (stringify(value) ?? "")
}

function queryOptions(entry: PanelQuery): string {
  return Object.entries(entry)
    .filter(([key]) => key !== "ref" && key !== "query")
    .flatMap(([key, value]) => {
      if (value === false || value === undefined) return []
      if (value === true) return [key === "hide" ? "hidden" : key]
      return [`${key}: ${scalar(value)}`]
    })
    .join(", ")
}

export function shouldLabelQueries(
  field: string,
  reorder: boolean,
  ...values: unknown[]
): boolean {
  if (reorder) return false
  return values.some((value) => {
    const entries = queryEntries(field, value)
    return (
      entries !== null &&
      (entries.length > 1 || entries.some((entry) => hasExplicitRef(entry)))
    )
  })
}

function hasExplicitRef(entry: PanelQuery): boolean {
  return entry.ref !== undefined && entry.ref !== ""
}

function queryBlocks(entries: PanelQuery[], label: boolean): ValueBlock[] {
  return entries.map((entry, index) => ({
    label: label
      ? `Query ${queryRef(hasExplicitRef(entry) ? entry : withoutKeys(entry, ["ref"]), index)}`
      : undefined,
    text: entry.query,
    options: queryOptions(entry),
  }))
}

function reorderLabel(field: string, key: string, titles: TitleMaps): string {
  if (field === "panel order") {
    return titles.to.get(key) ?? titles.from.get(key) ?? key
  }
  return field === "query order" ? `Query ${key}` : key
}

function reorderText(
  field: string,
  value: unknown[],
  titles: TitleMaps
): string {
  return value
    .map(
      (item, index) =>
        `${index + 1}. ${reorderLabel(field, String(item), titles)}`
    )
    .join("\n")
}

type WholePanel = {
  type: string
  gridPos: object
  title?: unknown
  queries?: unknown
}

function isWholePanel(value: unknown): value is WholePanel {
  if (typeof value !== "object" || value === null || Array.isArray(value)) {
    return false
  }
  const type = "type" in value ? value.type : undefined
  const gridPos = "gridPos" in value ? value.gridPos : undefined
  return (
    typeof type === "string" && typeof gridPos === "object" && gridPos !== null
  )
}

function panelSummary(panel: WholePanel): string {
  return typeof panel.title === "string" && panel.title !== ""
    ? `${panel.title} · ${panel.type}`
    : panel.type
}

function panelBlocks(panel: WholePanel): ValueBlock[] {
  return [
    { label: "Panel", text: panelSummary(panel), options: "" },
    ...queryBlocks(queryEntries("queries", panel.queries) ?? [], true),
    { text: plainText(panel), options: "", json: true },
  ]
}

function plainText(value: unknown): string {
  if (typeof value === "string") return value
  if (value === undefined) return ""
  return stringify(value, null, 2) ?? ""
}

export function formatValue(
  field: string,
  value: unknown,
  titles: TitleMaps,
  reorder: boolean,
  labelQueries: boolean
): ValueBlock[] {
  if (reorder && Array.isArray(value)) {
    return [{ text: reorderText(field, value, titles), options: "" }]
  }
  const entries = queryEntries(field, value)
  if (entries !== null) return queryBlocks(entries, labelQueries)
  if (isWholePanel(value)) return panelBlocks(value)
  return (
    queryChangeBlocks(field, value) ?? [{ text: plainText(value), options: "" }]
  )
}

export function limitBlocks(
  blocks: ValueBlock[],
  limit: number
): { blocks: ValueBlock[]; cut: boolean } {
  const shown: ValueBlock[] = []
  let remaining = limit
  for (const block of blocks) {
    if (block.json) {
      shown.push(block)
      continue
    }
    if (remaining === 0) return { blocks: shown, cut: true }
    const { text, options } = block
    if (text.length + options.length <= remaining) {
      shown.push(block)
      remaining -= text.length + options.length
      continue
    }
    if (text.length <= remaining) {
      shown.push({
        ...block,
        options: `${options.slice(0, remaining - text.length)}...`,
      })
    } else {
      const keptOptions = Math.min(options.length, remaining)
      shown.push({
        ...block,
        text: `${text.slice(0, remaining - keptOptions)}...`,
        options:
          options.length > remaining
            ? `${options.slice(0, remaining)}...`
            : options,
      })
    }
    return { blocks: shown, cut: true }
  }
  return { blocks: shown, cut: false }
}
