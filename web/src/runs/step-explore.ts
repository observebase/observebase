import type { components } from "@/api/schema.gen"
import { exploreLink, type ExploreKind } from "@/datasources/sources"
import { logsDatasourceTypes } from "@/logs/search"
import { metricsDatasourceTypes } from "@/metrics/search"

type StepQuery = components["schemas"]["AgentStepQuery"]

const variableReference = /\$(?:[A-Za-z]|\{)/

const traceTypes = ["tempo", "jaeger"]

export function stepExploreKind(type: string): ExploreKind | null {
  if (metricsDatasourceTypes.some((known) => known === type)) return "metrics"
  if (logsDatasourceTypes.some((known) => known === type)) return "logs"
  if (traceTypes.includes(type)) return "traces"
  return null
}

export type StepRange = { from: string | null; to: string | null }

export function stepExploreTarget(
  query: Pick<StepQuery, "datasource_uid" | "text">,
  tool: string,
  type: string | undefined,
  range: StepRange
): ReturnType<typeof exploreLink> | null {
  if (type === undefined) return null
  const kind = stepExploreKind(type)
  const text = query.text.trim()
  if (kind === null || text === "" || variableReference.test(text)) return null
  const window =
    range.from === null || range.to === null
      ? {}
      : { from: range.from, to: range.to }
  const table = kind === "metrics" && tool === "query_instant"
  return exploreLink(kind, query.datasource_uid, {
    q: text,
    ...window,
    ...(table ? { mode: "table" as const } : {}),
  })
}
