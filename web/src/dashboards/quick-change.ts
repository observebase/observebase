import {
  useMutation,
  useMutationState,
  useQueryClient,
  type Mutation,
} from "@tanstack/react-query"

import { sentence } from "@/api/errors"
import { dashboardKeys } from "@/api/keys"
import type { Dashboard } from "@/spec"

import { saveProblemFrom } from "./edit/save-problem"
import {
  asDashboardSpec,
  latestDashboardQuery,
  sendPanelPatch,
  sendVersion,
  useStoreOutcome,
  type PanelPatch,
} from "./queries"
import type { SaveOutcome } from "./save-outcome"

export type QuickChange = {
  summary: string
  show: (spec: Dashboard) => Dashboard
  patch?: (spec: Dashboard) => PanelPatch
  acceptEmpty?: boolean
}

const conflictText = "Someone saved a newer version first. Try again."

export function quickChangeProblem(failure: unknown, heading: string): string {
  const problem = saveProblemFrom(failure, heading)
  switch (problem.kind) {
    case "conflict":
      return `${heading} ${conflictText}`
    case "invalid":
      return [heading, ...problem.lines].join(" ")
    case "failed":
      return `${heading} ${sentence(problem.message)}`
  }
}

export function useQuickChange(id: string) {
  const queryClient = useQueryClient()
  const latest = latestDashboardQuery(queryClient, id)
  const storeOutcome = useStoreOutcome(id)
  return useMutation({
    mutationKey: dashboardKeys.quickSaves(id),
    scope: { id: dashboardKeys.quickSaves(id).join("/") },
    mutationFn: async ({ summary, show, patch, acceptEmpty }: QuickChange) => {
      const { version } = await queryClient.query({
        ...latest,
        staleTime: "static",
      })
      const spec = asDashboardSpec(version.spec)
      const save = { summary, parent_version: version.version }
      return patch === undefined
        ? sendVersion(id, { ...save, spec: show(spec), propose: false })
        : sendPanelPatch(id, {
            ...save,
            patch: patch(spec),
            acceptEmpty: acceptEmpty === true,
          })
    },
    onSuccess: storeOutcome,
    onError: (failure) =>
      saveProblemFrom(failure, "").kind === "conflict"
        ? queryClient.invalidateQueries({ queryKey: latest.queryKey })
        : undefined,
  })
}

export type PendingChanges = readonly (QuickChange | undefined)[]

export function usePendingChanges(id: string): PendingChanges {
  return useMutationState({
    filters: { mutationKey: dashboardKeys.quickSaves(id), status: "pending" },
    select: (mutation: Mutation<SaveOutcome, Error, QuickChange>) =>
      mutation.state.variables,
  })
}

export function withChanges(
  saved: Dashboard,
  pending: PendingChanges
): Dashboard {
  return pending.reduce((spec, change) => change?.show(spec) ?? spec, saved)
}
