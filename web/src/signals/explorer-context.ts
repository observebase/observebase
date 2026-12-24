import type { components } from "@/api/schema.gen"
import { formOf, type QueryLanguage } from "@/logs/query-form"
import type { TurnScope } from "@/conversation/send-plan"
import { isRangeTooLong, maxRangeDays, resolveTime } from "@/lib/time"

import type { ResultCount } from "./result-model"
import type { Signal } from "./signal"

type QueryRef = components["schemas"]["ContextRefInput"]
type Language = NonNullable<QueryRef["language"]>

export type ExplorerView = {
  signal: Signal
  datasourceUid: string
  datasourceType: string
  queryLanguage?: QueryLanguage
  query: string | undefined
  range: { from: string; to: string }
  count: ResultCount | null
}

export function explorerScope(view: ExplorerView): TurnScope {
  const range = clampedRange(view.range)
  return {
    from: range.from,
    to: range.to,
    datasourceUids: [view.datasourceUid],
    signal: view.signal,
  }
}

const maxQueryCodePoints = 1000
const dayMs = 86_400_000

function languageOf(view: ExplorerView, query: string): Language | undefined {
  switch (view.signal) {
    case "metrics":
      return "promql"
    case "logs":
      switch (view.datasourceType) {
        case "loki":
          return "logql"
        case "clickhouse":
          return "sql"
        case "elasticsearch":
        case "opensearch": {
          const form = formOf(query, view.queryLanguage)
          return form === "dsl" ? undefined : form
        }
        default:
          return undefined
      }
    case "traces":
      if (view.datasourceType === "jaeger") return "tags"
      if (view.datasourceType !== "tempo") return undefined
      return query.startsWith("{") ? "traceql" : "tags"
  }
}

export function clampedRange(
  range: { from: string; to: string },
  now = Date.now()
): { from: string; to: string } {
  if (!isRangeTooLong(range.from, range.to, now)) return range
  const end = resolveTime(range.to, now, true)
  return { from: String(end - maxRangeDays * dayMs), to: range.to }
}

export type ExplorerQuery =
  { state: "none" } | { state: "too_long" } | { state: "ready"; ref: QueryRef }

export function explorerQuery(view: ExplorerView): ExplorerQuery {
  const query = view.query?.trim()
  if (query === undefined || query === "") return { state: "none" }
  if (Array.from(query).length > maxQueryCodePoints) {
    return { state: "too_long" }
  }
  const language = languageOf(view, query)
  const range = clampedRange(view.range)
  return {
    state: "ready",
    ref: {
      kind: "query",
      parent_id: view.datasourceUid,
      query,
      ...(language === undefined ? {} : { language }),
      from: range.from,
      to: range.to,
    },
  }
}
