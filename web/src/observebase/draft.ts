import { useMutation, useQueryClient } from "@tanstack/react-query"

import { api } from "@/api/client"
import { ApiError, problemText, unwrap } from "@/api/errors"
import { dashboardKeys, observebaseKeys } from "@/api/keys"
import type { components } from "@/api/schema.gen"
import { isRecord } from "@/lib/parse"

import type { ObservebaseRequest } from "./queries"

export type DashboardDraft = components["schemas"]["DashboardDraft"]
type MergeConflict = components["schemas"]["MergeConflict"]
type SavedDraft =
  | components["schemas"]["AgentBuildSaved"]
  | components["schemas"]["AgentDraftProposed"]

export function saveDraftLabel(
  canSave: DashboardDraft["can_save"],
  latestVersion: number
): string | null {
  switch (canSave) {
    case "version":
      return `Save as version ${latestVersion + 1}`
    case "proposal":
      return "Propose changes"
    case null:
      return null
  }
}

export function changedText(summary: string): string {
  const trimmed = summary.trim()
  return trimmed === ""
    ? "Changed, not saved"
    : `Changed, not saved: ${trimmed}`
}

export type DraftOutcome =
  | { kind: "open"; text: string }
  | { kind: "kept"; text: string }
  | { kind: "carried"; text: string }
  | { kind: "saved"; text: string; version: number | null }
  | { kind: "proposed"; text: string; proposalId: string | null }
  | { kind: "discarded"; text: string }

export const keptText = "Your unsaved changes are still there."

export function draftOutcome(request: {
  state: ObservebaseRequest["state"]
  draft?: ObservebaseRequest["draft"] | undefined
}): DraftOutcome | null {
  const draft = request.draft ?? null
  if (draft === null) return null
  switch (draft.state) {
    case "open":
      return request.state === "failed" || request.state === "canceled"
        ? { kind: "kept", text: keptText }
        : { kind: "open", text: changedText(draft.summary) }
    case "carried":
      return { kind: "carried", text: "Changed, continued in a later step" }
    case "saved":
      return {
        kind: "saved",
        text:
          draft.version === null
            ? "Saved"
            : `Saved as version ${draft.version}`,
        version: draft.version,
      }
    case "proposed":
      return {
        kind: "proposed",
        text: "Proposed",
        proposalId: draft.proposal_id,
      }
    case "discarded":
      return { kind: "discarded", text: "Discarded" }
  }
}

export function savedDraftText(saved: SavedDraft): string {
  return "proposal_id" in saved
    ? "Proposed for an editor to merge"
    : `Saved as version ${saved.version}`
}

function joined(names: readonly string[]): string {
  if (names.length < 2) return names.join("")
  return `${names.slice(0, -1).join(", ")} and ${names.at(-1) ?? ""}`
}

function conflictName(
  conflict: MergeConflict,
  titles: ReadonlyMap<string, string>
): string {
  switch (conflict.kind) {
    case "panel":
      return `"${titles.get(conflict.id) || conflict.id}"`
    case "variable":
      return `the variable ${conflict.id}`
    case "setting":
      return "the dashboard settings"
  }
}

export function draftConflictText(
  conflicts: readonly MergeConflict[],
  titles: ReadonlyMap<string, string>
): string {
  const names = [
    ...new Set(conflicts.map((conflict) => conflictName(conflict, titles))),
  ]
  const changed = "The dashboard changed since these changes started"
  return names.length === 0
    ? `${changed}. Your changes are kept.`
    : `${changed}, in ${joined(names)}. Your changes are kept.`
}

const runningText = "A follow-up is still working on these changes."
const goneText = "These changes were already saved or discarded."

export function saveDraftErrorText(
  error: unknown,
  titles: ReadonlyMap<string, string>
): string {
  if (error instanceof ApiError && error.code === "version_conflict") {
    return draftConflictText(error.conflicts, titles)
  }
  return problemText(error, {
    codes: { build_running: runningText },
    notFound: goneText,
    fallback: "The changes could not be saved.",
  })
}

export function discardDraftErrorText(error: unknown): string {
  return problemText(error, {
    codes: { build_running: runningText, not_a_draft: goneText },
    notFound: goneText,
    fallback: "The changes could not be discarded.",
  })
}

export function showsEndedDraft(
  run: unknown,
  dashboardId: string,
  holder: string | undefined
): boolean {
  return (
    isRecord(run) &&
    run.dashboard_id === dashboardId &&
    run.id !== holder &&
    isRecord(run.draft) &&
    run.draft.state === "open"
  )
}

export function useDiscardDraft(runId: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: () =>
      api
        .DELETE("/runs/{id}/build", { params: { path: { id: runId } } })
        .then(unwrap),
    onSuccess: ({ request }) => {
      queryClient.setQueryData(observebaseKeys.request(runId), request)
      if (request.dashboard_id !== null) {
        void queryClient.invalidateQueries({
          queryKey: dashboardKeys.latest(request.dashboard_id),
        })
      }
    },
  })
}
