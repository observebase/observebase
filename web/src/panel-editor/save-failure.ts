import { ApiError } from "@/api/errors"
import { isTransient } from "@/api/issues"
import { isDataPanel, queryRef } from "@/spec"

import type { EditablePanel } from "./draft"
import {
  onlyEmptyResult,
  querySources,
  transientLines,
  type Problem,
} from "./save-problem"

type Attempt = {
  onDashboard: boolean
  pointer: string
  panel: EditablePanel
  resolve: (ref: string) => string
}

function refusalOf(
  error: ApiError,
  { pointer, panel, resolve }: Attempt
): Problem {
  const { issues } = error
  if (issues.length > 0 && issues.every(isTransient)) {
    return {
      kind: "transient",
      lines: transientLines(issues, pointer, querySources(panel, resolve)),
    }
  }
  const [firstIssue] = issues
  if (firstIssue !== undefined && onlyEmptyResult(issues)) {
    return { kind: "empty", message: firstIssue.message }
  }
  return {
    kind: "rejected",
    issues,
    pointer,
    refs: isDataPanel(panel) ? panel.queries.map(queryRef) : [],
  }
}

export function saveFailure(error: unknown, attempt: Attempt): Problem | null {
  if (error instanceof ApiError) {
    if (error.status === 409 && error.latestVersion !== undefined) {
      return {
        kind: "conflict",
        latest: error.latestVersion,
        conflicts: error.conflicts,
      }
    }
    if (error.status === 409 && !attempt.onDashboard) return null
    if (
      error.status === 422 &&
      (attempt.onDashboard || error.issues.length > 0)
    ) {
      return refusalOf(error, attempt)
    }
  }
  return {
    kind: "failed",
    message: error instanceof Error ? error.message : "The save failed.",
  }
}
