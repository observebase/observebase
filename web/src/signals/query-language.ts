import { defaultLanguage, formOf } from "@/logs/query-form"
import type { LogSource } from "@/logs/search"

import type { Signal } from "./signal"

export function queryLanguage(
  signal: Signal,
  source: LogSource,
  query: string
): string {
  const { type } = source
  if (signal === "metrics") return "promql"
  if (signal === "logs") {
    if (type === "loki") return "logql"
    if (type === "clickhouse") return "sql"
    return formOf(query, defaultLanguage(source)) === "lucene"
      ? "lucene"
      : "kql"
  }
  if (type === "tempo") return "traceql"
  return type === "clickhouse" ? "sql" : "tags"
}
