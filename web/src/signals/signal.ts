import type { components } from "@/api/schema.gen"
import type { DatasourceType } from "@/datasources/draft"
import type { DatasourceStatus } from "@/datasources/queries"
import { browsableSources, sourcesOf } from "@/datasources/sources"
import { isOneOf } from "@/lib/parse"
import { upperFirst } from "@/lib/text"

export type Signal = NonNullable<components["schemas"]["Scope"]["signal"]>

const signals: readonly Signal[] = ["logs", "traces", "metrics"]

export function signalWord(signal: Signal): string {
  return upperFirst(signal)
}

export function signalPath(signal: Signal) {
  switch (signal) {
    case "logs":
      return "/logs"
    case "traces":
      return "/traces"
    case "metrics":
      return "/explore/metrics"
  }
}

export function signalOf(
  scope: { signal?: string | undefined } | null | undefined
): Signal | null {
  const signal = scope?.signal
  return isOneOf(signals, signal) ? signal : null
}

export const signalText = {
  logs: {
    name: "Logs",
    heading: "What do you want to find in logs?",
    allSources: "All log sources",
    placeholder: "Search or ask about your logs",
  },
  traces: {
    name: "Traces",
    heading: "What do you want to find in traces?",
    allSources: "All trace sources",
    placeholder: "Search or ask about your traces",
  },
  metrics: {
    name: "Metrics",
    heading: "What do you want to see in metrics?",
    allSources: "All metric sources",
    placeholder: "Search or ask about your metrics",
  },
} as const satisfies Record<
  Signal,
  { name: string; heading: string; allSources: string; placeholder: string }
>

export const signalSourceTypes: Record<Signal, readonly DatasourceType[]> = {
  logs: ["loki", "clickhouse", "elasticsearch", "opensearch"],
  traces: ["tempo", "jaeger", "clickhouse"],
  metrics: ["prometheus"],
}

export function signalSources(
  signal: Signal,
  datasources: readonly DatasourceStatus[] | undefined
): DatasourceStatus[] {
  return browsableSources(signal, sourcesOf(signal, datasources))
}

const languageLabels: Record<string, string> = {
  logql: "LogQL",
  lucene: "Lucene",
  kql: "KQL",
  sql: "SQL",
  traceql: "TraceQL",
  tags: "Tags",
  promql: "PromQL",
}

export function languageLabel(language: string): string {
  return languageLabels[language] ?? language
}
