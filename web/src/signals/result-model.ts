import type { components } from "@/api/schema.gen"
import { windowText } from "@/runs/run-record"
import { logsLink, metricsLink, tracesLink } from "@/lib/links"

import { signalWord } from "./signal"

export type RunResult = components["schemas"]["RunResult"]
export type LogsSnapshot = components["schemas"]["LogsSnapshot"]
export type TracesSnapshot = components["schemas"]["TracesSnapshot"]
export type MetricsSnapshot = components["schemas"]["MetricsSnapshot"]

const maxCardsPerAnswer = 2

const languageLabels: Record<RunResult["language"], string> = {
  logql: "LogQL",
  lucene: "Lucene",
  kql: "KQL",
  sql: "SQL",
  traceql: "TraceQL",
  tags: "Tags",
  promql: "PromQL",
}

export function languageLabel(language: RunResult["language"]): string {
  return languageLabels[language]
}

export function cardsShown(
  results: readonly RunResult[] | undefined,
  runKind: string
): readonly RunResult[] {
  if (results === undefined) return []
  return runKind === "search" ? results : results.slice(0, maxCardsPerAnswer)
}

type ResultCount = { count: number; noun: "lines" | "traces" }

const countPattern = /^([\d,]+) (lines?|traces?)\b/

export function resultCount(result: RunResult): ResultCount | null {
  const match = countPattern.exec(result.summary)
  const digits = match?.[1]?.replaceAll(",", "")
  const noun = match?.[2]
  if (digits === undefined || noun === undefined) return null
  return {
    count: Number(digits),
    noun: noun.startsWith("line") ? "lines" : "traces",
  }
}

function countWords({ count, noun }: ResultCount): string {
  const singular = noun === "lines" ? "line" : "trace"
  return `${count.toLocaleString("en")} ${count === 1 ? singular : noun}`
}

export function openLabel(result: RunResult): string {
  const base = `Open in ${signalWord(result.signal)}`
  const count = resultCount(result)
  return count === null ? base : `${base} · ${countWords(count)}`
}

export function chipLabel(found: string | null): string {
  return found === null ? "These results" : `These results · ${found}`
}

export function foundNothing({ snapshot }: RunResult): boolean {
  if (isLogs(snapshot)) {
    return (
      snapshot.lines.length === 0 &&
      snapshot.patterns.length === 0 &&
      snapshot.histogram.every((bucket) => bucket.count === 0)
    )
  }
  if (isTraces(snapshot)) return snapshot.traces.length === 0
  return isMetrics(snapshot) && snapshot.series.length === 0
}

export function summaryLine(result: RunResult): string {
  const window = windowText({ from: result.from, to: result.to, as_of: null })
  return [window, result.summary]
    .filter((part) => part !== null && part !== "")
    .join(" · ")
}

export type ExplorerOrigin = { chat: string; message: string }

export function epoch(iso: string): string | undefined {
  const at = Date.parse(iso)
  return Number.isNaN(at) ? undefined : String(at)
}

export function explorerLink(result: RunResult, origin: ExplorerOrigin | null) {
  const from = epoch(result.from)
  const to = epoch(result.to)
  const search = {
    q: result.query,
    ...(from === undefined || to === undefined ? {} : { from, to }),
    ...(origin === null ? {} : { chat: origin.chat, message: origin.message }),
  }
  switch (result.signal) {
    case "logs":
      return logsLink(result.datasource_uid, search)
    case "traces":
      return tracesLink(result.datasource_uid, search)
    case "metrics":
      return metricsLink(result.datasource_uid, search)
  }
}

export function isLogs(
  snapshot: RunResult["snapshot"]
): snapshot is LogsSnapshot {
  return "lines" in snapshot
}

export function isTraces(
  snapshot: RunResult["snapshot"]
): snapshot is TracesSnapshot {
  return "traces" in snapshot
}

export function isMetrics(
  snapshot: RunResult["snapshot"]
): snapshot is MetricsSnapshot {
  return "series" in snapshot
}

export function patternShare(count: number, top: number): number {
  return top <= 0 ? 0 : Math.max(2, Math.round((count / top) * 100))
}

export function durationText(ms: number): string {
  if (ms >= 1000) return `${(ms / 1000).toFixed(1)} s`
  return `${Math.round(ms)} ms`
}

export function seriesNames(series: MetricsSnapshot["series"]): string[] {
  const keys = new Set(
    series.flatMap(({ labels }) => Object.keys(labels ?? {}))
  )
  const telling = [...keys]
    .sort()
    .filter(
      (key) => new Set(series.map(({ labels }) => labels?.[key])).size > 1
    )
  return series.map(({ name, labels }) => {
    const values = telling.flatMap((key) => labels?.[key] ?? [])
    return values.length === 0 ? name : values.join(", ")
  })
}
