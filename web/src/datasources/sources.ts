import { docsPageUrl } from "@/lib/docs"
import { withoutKeys } from "@/lib/without-keys"
import { auditDatasourceUid } from "@/audit/audit-source"
import {
  logsLink,
  logsPath,
  metricsLink,
  metricsPath,
  tracesLink,
  tracesPath,
} from "@/lib/links"
import { eligibleDatasources, ofTypes } from "@/logs/datasource-picker"
import { carriedQuery, defaultLanguage } from "@/logs/query-form"
import {
  isSearchFamily,
  logsDatasourceTypes,
  queryModeLabel,
  type LogSource,
  type LogsSearch,
} from "@/logs/search"
import { metricsDatasourceTypes, type MetricsSearch } from "@/metrics/search"
import type { SubNavRow } from "@/shell/nav"
import { canSearchTraces, type TraceSearch } from "@/traces/search"

import type { DatasourceStatus } from "./queries"

export type ExploreKind = "logs" | "traces" | "metrics"

const exploreKinds = ["logs", "traces", "metrics"] as const

export const exploreText = {
  logs: { page: "Logs", word: "log", sources: "Log sources", path: "/logs" },
  traces: {
    page: "Traces",
    word: "trace",
    sources: "Trace sources",
    path: "/traces",
  },
  metrics: {
    page: "Metrics",
    word: "metric",
    sources: "Metric sources",
    path: "/explore/metrics",
  },
} as const

export function isSourcePage(kind: ExploreKind, pathname: string): boolean {
  return pathname.startsWith(`${exploreText[kind].path}/`)
}

const listedSourceCap = 5

const acceptedBy: Record<
  ExploreKind,
  (datasource: DatasourceStatus) => boolean
> = {
  logs: ofTypes(logsDatasourceTypes),
  traces: canSearchTraces,
  metrics: ofTypes(metricsDatasourceTypes),
}

export function sourcesOf(
  kind: ExploreKind,
  list: readonly DatasourceStatus[] | undefined
): DatasourceStatus[] {
  return eligibleDatasources(list, acceptedBy[kind])
}

export function browsableSources(
  kind: ExploreKind,
  sources: readonly DatasourceStatus[]
): DatasourceStatus[] {
  return kind === "logs"
    ? sources.filter((source) => source.uid !== auditDatasourceUid)
    : [...sources]
}

export function sourceLanguage(kind: ExploreKind, source: LogSource): string {
  if (kind === "metrics") return "PromQL"
  if (kind === "logs") return queryModeLabel(source)
  const { type } = source
  if (type === "tempo") return "TraceQL"
  if (type === "clickhouse" || type === "jaeger") return "Search"
  return "Query"
}

export const kqlReferenceUrl = docsPageUrl(
  "use/logs#kql-on-elasticsearch-and-opensearch"
)

const referenceUrls: Record<string, string> = {
  KQL: kqlReferenceUrl,
  Lucene:
    "https://www.elastic.co/docs/explore-analyze/query-filter/languages/lucene-query-syntax",
  LogQL: "https://grafana.com/docs/loki/latest/query/",
  PromQL: "https://prometheus.io/docs/prometheus/latest/querying/basics/",
  SQL: "https://clickhouse.com/docs/sql-reference",
  TraceQL: "https://grafana.com/docs/tempo/latest/traceql/",
}

export function languageReference(
  kind: ExploreKind,
  source: LogSource
): { label: string; url: string } | null {
  const language = sourceLanguage(kind, source)
  const url = referenceUrls[language]
  return url === undefined ? null : { label: `${language} reference`, url }
}

function byName(first: DatasourceStatus, second: DatasourceStatus): number {
  return (
    first.name.localeCompare(second.name, undefined, {
      sensitivity: "base",
    }) || first.uid.localeCompare(second.uid)
  )
}

export function orderSources(
  sources: readonly DatasourceStatus[],
  recent: readonly string[]
): DatasourceStatus[] {
  const used = recent.flatMap((uid) => {
    const source = sources.find((candidate) => candidate.uid === uid)
    return source === undefined ? [] : [source]
  })
  const usedSources = new Set(used)
  const rest = sources.filter((source) => !usedSources.has(source)).sort(byName)
  return [...used, ...rest]
}

export function defaultSource(
  kind: ExploreKind,
  sources: readonly DatasourceStatus[],
  recent: readonly string[]
): DatasourceStatus | undefined {
  const ordered = orderSources(sources, recent)
  const wasUsed = recent.some((uid) =>
    sources.some((source) => source.uid === uid)
  )
  if (wasUsed || kind !== "traces") return ordered[0]
  return ordered.find((source) => source.type === "tempo") ?? ordered[0]
}

export function listedSources(ordered: readonly DatasourceStatus[]): {
  shown: DatasourceStatus[]
  more: boolean
} {
  if (ordered.length < 2) return { shown: [], more: false }
  return {
    shown: ordered.slice(0, listedSourceCap),
    more: ordered.length > listedSourceCap,
  }
}

export function sourceRows(
  kind: ExploreKind,
  sources: readonly DatasourceStatus[]
): SubNavRow[] {
  const pathOf = { logs: logsPath, traces: tracesPath, metrics: metricsPath }[
    kind
  ]
  return sources.map(({ uid }) => ({ id: uid, paths: [pathOf(uid)] }))
}

export function exploreKindOfPath(pathname: string): ExploreKind | undefined {
  return exploreKinds.find((kind) => isSourcePage(kind, pathname))
}

export function carriedRange(search: {
  from?: string
  to?: string
}): { from: string; to: string } | Record<string, never> {
  return search.from !== undefined && search.to !== undefined
    ? { from: search.from, to: search.to }
    : {}
}

export function exploreLink(
  kind: ExploreKind,
  uid: string,
  search: LogsSearch | TraceSearch | MetricsSearch
) {
  if (kind === "logs") return logsLink(uid, search)
  if (kind === "traces") return tracesLink(uid, search)
  return metricsLink(uid, search)
}

export function logsSwitchSearch(
  current: LogsSearch,
  from: LogSource | undefined,
  to: LogSource
): LogsSearch {
  const dropped = withoutKeys(current, ["ask", "line", "cols", "saved", "page"])
  if (
    from === undefined ||
    !isSearchFamily(from.type) ||
    !isSearchFamily(to.type)
  ) {
    return withoutKeys(dropped, ["q"])
  }
  const { q } = dropped
  return q === undefined
    ? dropped
    : {
        ...dropped,
        q: carriedQuery(q, defaultLanguage(from), defaultLanguage(to)),
      }
}

export function tracesSwitchSearch(
  current: TraceSearch,
  fromType: string,
  toType: string
): TraceSearch {
  const dropped = withoutKeys(current, ["ask", "page"])
  return fromType === toType ? dropped : withoutKeys(dropped, ["q"])
}

export function metricsSwitchSearch(current: MetricsSearch): MetricsSearch {
  return withoutKeys(current, ["ask"])
}

export function carriesSearch(search: Record<string, unknown>): boolean {
  return Object.values(search).some((value) => value !== undefined)
}
