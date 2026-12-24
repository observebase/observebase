import { api } from "@/api/client"
import { ApiError, NetworkError, unwrap } from "@/api/errors"
import type { components } from "@/api/schema.gen"
import { wasDropped, type DraftJob } from "@/drafts/draft-job"
import { exploreErrorText } from "@/logs/explore"

type DraftQuery = components["schemas"]["DraftQuery"]

type TraceFilters = components["schemas"]["TraceFilters"]

export type DraftSignal = "logs" | "traces" | "metrics"

export type DraftAnswer = {
  query: string
  language: DraftQuery["language"]
  traceFilters: TraceFilters | null
  explanation: string
  warnings: string[]
}

export type DraftFailure =
  | { kind: "cannot_translate"; reason: string }
  | { kind: "error"; text: string }
  | { kind: "aborted" }

export function askForQuery(
  uid: string,
  body: { question: string; from: string; to: string; signal: DraftSignal }
): Promise<DraftJob> {
  return api
    .POST("/datasources/{uid}/draft-query", { params: { path: { uid } }, body })
    .then(unwrap)
}

export function answerOf({ query }: DraftJob): DraftAnswer {
  if (query === undefined) throw new Error("The draft holds no query.")
  return {
    query: query.query,
    language: query.language,
    traceFilters: query.trace_filters,
    explanation: query.explanation,
    warnings: query.warnings,
  }
}

export function draftFailure(error: unknown): DraftFailure {
  if (wasDropped(error)) return { kind: "aborted" }
  if (error instanceof ApiError) {
    return error.code === "cannot_translate"
      ? { kind: "cannot_translate", reason: error.message }
      : { kind: "error", text: error.message }
  }
  if (error instanceof NetworkError) {
    return { kind: "error", text: exploreErrorText(error) }
  }
  return { kind: "error", text: "The question could not be sent. Try again." }
}
