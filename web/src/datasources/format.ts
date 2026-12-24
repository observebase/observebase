import type { StatusTone } from "@/components/status-label"

import type { DatasourceStatus } from "./queries"

export function typeLabel(type: string): string {
  switch (type) {
    case "prometheus":
      return "Prometheus"
    case "clickhouse":
      return "ClickHouse, read only"
    case "loki":
      return "Loki"
    case "tempo":
      return "Tempo"
    case "jaeger":
      return "Jaeger"
    case "elasticsearch":
      return "Elasticsearch"
    case "opensearch":
      return "OpenSearch"
    default:
      return type
  }
}

export type ExploreTarget = "logs" | "traces" | "metrics"

export function exploreTargets(type: string): ExploreTarget[] {
  switch (type) {
    case "clickhouse":
      return ["logs", "traces"]
    case "loki":
    case "elasticsearch":
    case "opensearch":
      return ["logs"]
    case "tempo":
    case "jaeger":
      return ["traces"]
    case "prometheus":
      return ["metrics"]
    default:
      return []
  }
}

export function sourceLabel(source: DatasourceStatus["source"]): string {
  switch (source) {
    case "file":
      return "From file"
    case "app":
      return "Added in the app"
    case "builtin":
      return "Built in"
  }
}

type Named = Pick<DatasourceStatus, "uid" | "name">

export function rowLabel(datasource: Named, all: readonly Named[]): string {
  const shared = all.some(
    (other) => other.uid !== datasource.uid && other.name === datasource.name
  )
  return shared ? `${datasource.name} (${datasource.uid})` : datasource.name
}

export function usageLabel(count: number): string {
  if (count === 0) return "No dashboards"
  if (count === 1) return "1 dashboard"
  return `${count} dashboards`
}

type FailureKind = NonNullable<DatasourceStatus["failure_kind"]>

const unreachableMessage = "The datasource is not answering"

export function failureAdvice(
  kind: FailureKind | undefined,
  message?: string | null
): string | undefined {
  switch (kind) {
    case "transient":
      return message === unreachableMessage
        ? "Check the address and that the Observebase server can reach it."
        : "This is usually temporary. Try again in a moment."
    case "credentials":
      return "Check the username, password or token."
    case "configuration":
      return "A setting needs to change before this works."
    case "unsupported":
      return "Connect a version the server supports."
    case "unknown":
      return "The server could not tell why the check failed."
    case undefined:
      return undefined
  }
}

export function statusOf(datasource: DatasourceStatus): {
  tone: StatusTone
  text: string
  advice?: string | undefined
} {
  if (datasource.healthy) return { tone: "ok", text: "Healthy" }
  return {
    tone: "critical",
    text: datasource.message
      ? `Unavailable: ${datasource.message}`
      : "Unavailable",
    advice: failureAdvice(datasource.failure_kind, datasource.message),
  }
}

const closingPunctuation = /[.!?]$/

export function statusExplanation(
  detail: string | undefined,
  advice: string | undefined
): string {
  return [detail, advice]
    .filter((part): part is string => part !== undefined && part !== "")
    .map((part) => (closingPunctuation.test(part) ? part : `${part}.`))
    .join(" ")
}
