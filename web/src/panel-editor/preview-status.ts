import { ApiError, failedQueryText } from "@/api/errors"
import type { WireFrame } from "@/dashboards/queries"
import { lowerFirst } from "@/lib/text"
import { formatShortRelative } from "@/lib/time"

export type PreviewStatus =
  | { kind: "empty"; ref: string }
  | { kind: "invalid"; reason?: string | undefined }
  | { kind: "waiting" }
  | { kind: "running" }
  | { kind: "ok"; executedAt: string; series: number }
  | { kind: "error"; text: string; inlineRef?: string | undefined }

export function seriesCount(
  frames: readonly Pick<WireFrame, "fields">[]
): number {
  let count = 0
  for (const frame of frames) {
    for (const field of frame.fields) {
      if (field.type === "number") count += 1
    }
  }
  return count
}

const queryFaultCodes = new Set([
  "query_invalid",
  "query_forbidden",
  "query_too_long",
  "expression_error",
  "unknown_datasource",
  "unknown_macro",
  "invalid_spec",
])

export function previewBlocksSave(error: unknown): boolean {
  return error instanceof ApiError && queryFaultCodes.has(error.code)
}

export function inlineErrorRef(
  error: unknown,
  inlineRefs: ReadonlySet<string>
): string | undefined {
  return error instanceof ApiError &&
    error.code === "query_invalid" &&
    error.ref !== undefined &&
    inlineRefs.has(error.ref)
    ? error.ref
    : undefined
}

export function previewErrorText(error: unknown): string {
  if (!(error instanceof ApiError)) return "The preview could not run."
  switch (error.code) {
    case "invalid_spec": {
      const first = error.issues[0]
      return first
        ? `The draft is not valid: ${first.message}`
        : "The draft is not valid."
    }
    case "too_many_requests":
      return "Too many requests right now. The preview runs again in a moment."
    case "datasource_unavailable":
      return error.ref === undefined
        ? "The datasource is not answering."
        : `Query ${error.ref} failed: the datasource is not answering.`
    case "query_timeout":
      return error.ref === undefined
        ? "The draft took too long to run."
        : `Query ${error.ref} failed: it took too long to run.`
    default:
      return failedQueryText(error)
  }
}

export function previewStatusText(status: PreviewStatus, now: number): string {
  switch (status.kind) {
    case "empty":
      return `Write query ${status.ref} to see a preview.`
    case "invalid":
      return status.reason === undefined
        ? "The draft is not valid yet."
        : `The draft is not valid yet: ${status.reason}.`
    case "waiting":
      return "Waiting for variables."
    case "running":
      return "Running the draft."
    case "ok":
      return `Draft ran ${lowerFirst(formatShortRelative(status.executedAt, now))}, ${status.series} series`
    case "error":
      return status.inlineRef === undefined
        ? "The draft did not run."
        : `Query ${status.inlineRef} has an error. Fix it to run the preview.`
  }
}
