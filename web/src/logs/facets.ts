import { queryOptions } from "@tanstack/react-query"

import { api } from "@/api/client"
import { ApiError, isRetryable, sentence, unwrap } from "@/api/errors"
import { exploreKeys, type LogFacetsParams } from "@/api/keys"
import type { components } from "@/api/schema.gen"
import { panelRequestLimiter } from "@/dashboards/limiter"
import { countText, lowerFirst } from "@/lib/text"
import { formatValue } from "@/lib/units"
import { requestZone } from "@/lib/time"

import { retryHelps } from "./explore"
import { appendKql, withKqlClause } from "./kql"
import { withClickhouseCondition, withLokiStage } from "./query-filters"
import { splitForm } from "./query-form"
import { isSearchFamily } from "./search"

type ServedFacets = components["schemas"]["LogFacets"]
export type FacetField = Omit<ServedFacets["fields"][number], "kind"> & {
  kind: string
}
export type LogFacets = Omit<ServedFacets, "fields"> & { fields: FacetField[] }
export type FacetValue = FacetField["values"][number]
export type FilterMode = "in" | "out"
export type FieldRow = { name: string; facet: FacetField | null }
export type FacetBasis = "exact" | "sampled" | "approximate"

export const topValues = 5
const facetsOpenKey = "observebase-logs-facets-open"

async function logFacetsRequest(
  uid: string,
  { query, from, to, limit, fields }: LogFacetsParams,
  signal?: AbortSignal
): Promise<LogFacets> {
  const timezone = requestZone("browser")
  return panelRequestLimiter.run(
    () =>
      api
        .POST("/datasources/{uid}/log-facets", {
          params: { path: { uid } },
          body: {
            query,
            from,
            to,
            limit,
            ...(timezone !== undefined && { timezone }),
            ...(fields !== undefined && { fields }),
          },
          ...(signal === undefined ? {} : { signal }),
        })
        .then(unwrap),
    signal
  )
}

export function logFacetsQuery(uid: string, params: LogFacetsParams) {
  return queryOptions({
    queryKey: exploreKeys.facets(uid, params),
    queryFn: ({ signal }) => logFacetsRequest(uid, params, signal),
    staleTime: 30_000,
    gcTime: 60_000,
    retry: (count, error) => count < 1 && isRetryable(error),
    refetchOnWindowFocus: false,
  })
}

export function facetsErrorText(error: unknown): {
  text: string
  retry: boolean
} {
  if (error instanceof ApiError && error.code === "query_invalid") {
    return { text: error.message, retry: false }
  }
  if (error instanceof ApiError && error.code === "query_timeout") {
    return {
      text: "Counting the fields timed out on this range. Retry, or choose a shorter range.",
      retry: true,
    }
  }
  if (error instanceof ApiError) {
    return {
      text: `The fields could not be counted: ${lowerFirst(sentence(error.message))}`,
      retry: retryHelps(error),
    }
  }
  return { text: "The fields could not be counted.", retry: true }
}

export function facetCountText(field: FacetField, value: FacetValue): string {
  if (field.unit === "bytes") return formatValue(value.count, "bytes")
  return value.count.toLocaleString("en")
}

export function facetBasis(facets: LogFacets, field: FacetField): FacetBasis {
  if (field.exact) return "exact"
  return facets.sampled ? "sampled" : "approximate"
}

export function basisNote(facets: LogFacets, field: FacetField): string {
  const basis = facetBasis(facets, field)
  if (basis === "sampled") {
    return `Counted over the newest ${facets.lines_sampled.toLocaleString("en")} lines.`
  }
  if (basis === "approximate") return "The counts are approximate."
  if (field.unit === "bytes") return "Counted in bytes from the stream index."
  return "Counted over every matching line."
}

export function barPercent(field: FacetField, value: FacetValue): number {
  const top = Math.max(0, ...field.values.map((item) => item.count))
  return top === 0 ? 0 : Math.round((value.count / top) * 100)
}

const kindBadges: Record<string, string> = {
  keyword: "k",
  text: "t",
  number: "#",
  date: "d",
  date_nanos: "d",
  boolean: "b",
  ip: "ip",
  flattened: "{}",
  label: "l",
  field: "f",
  metadata: "m",
  column: "c",
}

export function kindBadge(kind: string): string {
  return kindBadges[kind] ?? "?"
}

export function kindTitle(kind: string): string {
  const name = kind.replace(/_/g, " ")
  return `${name.charAt(0).toUpperCase()}${name.slice(1)} field`
}

export function topValuesTitle(count: number): string {
  return count === 1 ? "Top value" : `Top ${count} values`
}

export function fieldsNote(
  type: string,
  index: string | undefined,
  count: number | null
): string {
  const source = isSearchFamily(type)
    ? `the ${index ?? "index"} mapping`
    : type === "loki"
      ? "the stream labels"
      : "the table columns"
  if (count === null) return `From ${source}`
  const fields = count === 1 ? "1 field" : `${countText(count)} fields`
  return `From ${source}, ${fields}`
}

const keywordSuffix = ".keyword"

function isShadowSubfield(
  name: string,
  all: ReadonlySet<string>,
  counted: ReadonlyMap<string, FacetField>
): boolean {
  return (
    name.endsWith(keywordSuffix) &&
    !counted.has(name) &&
    all.has(name.slice(0, -keywordSuffix.length))
  )
}

export function fieldRows(
  names: readonly string[],
  facets: readonly FacetField[]
): FieldRow[] {
  const byName = new Map(facets.map((facet) => [facet.name, facet]))
  const all = new Set([...names, ...byName.keys()])
  return [...all]
    .filter((name) => !isShadowSubfield(name, all, byName))
    .sort((a, b) => a.localeCompare(b))
    .map((name) => ({ name, facet: byName.get(name) ?? null }))
}

export function splitFields(
  rows: readonly FieldRow[],
  selected: readonly string[],
  filter: string
): { selected: FieldRow[]; available: FieldRow[] } {
  const needle = filter.trim().toLowerCase()
  const shown = (row: FieldRow) => row.name.toLowerCase().includes(needle)
  const byName = new Map(rows.map((row) => [row.name, row]))
  const chosen = selected.map(
    (name) => byName.get(name) ?? { name, facet: null }
  )
  const chosenNames = new Set(selected)
  return {
    selected: chosen.filter(shown),
    available: rows.filter((row) => !chosenNames.has(row.name) && shown(row)),
  }
}

export function storedFacetsOpen(): boolean {
  try {
    return localStorage.getItem(facetsOpenKey) !== "false"
  } catch {
    return true
  }
}

export function storeFacetsOpen(open: boolean): void {
  try {
    localStorage.setItem(facetsOpenKey, String(open))
  } catch {
    return
  }
}

const columnName = /^[A-Za-z_][A-Za-z0-9_]*$/
const attributeName = /^LogAttributes\.(.+)$/

function logqlString(value: string): string {
  return JSON.stringify(value)
}

function sqlString(value: string): string {
  return `'${value.replace(/[\\']/g, "\\$&")}'`
}

function lokiFilter(
  query: string,
  field: string,
  value: string,
  mode: FilterMode
): string | null {
  if (!columnName.test(field)) return null
  const equal = `| ${field}=${logqlString(value)}`
  const unequal = `| ${field}!=${logqlString(value)}`
  return mode === "in"
    ? withLokiStage(query, equal, unequal)
    : withLokiStage(query, unequal)
}

function clickhouseFilter(
  query: string,
  field: string,
  value: string,
  mode: FilterMode
): string | null {
  const attribute = attributeName.exec(field)?.[1]
  const column =
    attribute !== undefined
      ? `LogAttributes[${sqlString(attribute)}]`
      : columnName.test(field)
        ? field
        : null
  if (column === null) return null
  const equal = `${column} = ${sqlString(value)}`
  const unequal = `${column} != ${sqlString(value)}`
  return mode === "in"
    ? withClickhouseCondition(query, equal, unequal)
    : withClickhouseCondition(query, unequal)
}

function searchFilter(
  query: string,
  field: string,
  value: string,
  mode: FilterMode
): string | null {
  const { form, body, offset } = splitForm(query)
  if (form !== "kql") return null
  const equal = appendKql("", field, value, false)
  const unequal = appendKql("", field, value, true)
  const next =
    mode === "in"
      ? withKqlClause(body, equal, unequal)
      : withKqlClause(body, unequal)
  return next === null ? null : query.slice(0, offset) + next
}

export function filterQuery(
  type: string,
  query: string,
  field: string,
  value: string,
  mode: FilterMode
): string | null {
  if (isSearchFamily(type)) return searchFilter(query, field, value, mode)
  if (type === "loki") return lokiFilter(query, field, value, mode)
  if (type === "clickhouse") return clickhouseFilter(query, field, value, mode)
  return null
}
