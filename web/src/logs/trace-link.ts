import type { DatasourceStatus } from "@/datasources/queries"
import type { LogEntry } from "@/panels/logs/logs-model"
import { cellText } from "./cell-text"

const traceIdText = /^[0-9a-fA-F]{16}$|^[0-9a-fA-F]{32}$/
const spanIdText = /^[0-9a-fA-F]{16}$/
const allZeros = /^0+$/

export function detailValue(detail: LogEntry["details"][number]): string {
  return "text" in detail
    ? detail.text
    : cellText(detail.field.values[detail.index])
}

export function traceIdOf(entry: LogEntry): string | null {
  for (const detail of entry.details) {
    if (detail.name.toLowerCase().replaceAll("_", "") !== "traceid") continue
    const text = detailValue(detail).trim()
    if (traceIdText.test(text) && !allZeros.test(text))
      return text.toLowerCase()
  }
  return null
}

export function spanIdOf(entry: LogEntry): string | undefined {
  for (const detail of entry.details) {
    if (detail.name.toLowerCase().replaceAll("_", "") !== "spanid") continue
    const text = detailValue(detail).trim()
    if (spanIdText.test(text) && !allZeros.test(text)) return text.toLowerCase()
  }
  return undefined
}

export function traceDatasourceFor(
  logs: DatasourceStatus,
  all: readonly DatasourceStatus[]
): string | null {
  if (logs.type === "clickhouse") return logs.uid
  const traces = all.filter((datasource) =>
    ["tempo", "jaeger"].includes(datasource.type)
  )
  return (traces.find((d) => d.type === "tempo") ?? traces[0])?.uid ?? null
}

export function traceRangeAround(timeMs: number): { from: string; to: string } {
  return {
    from: String(timeMs - 3_600_000),
    to: String(timeMs + 3_600_000),
  }
}
