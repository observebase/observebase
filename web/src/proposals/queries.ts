import {
  queryOptions,
  useMutation,
  useQueryClient,
} from "@tanstack/react-query"

import { api } from "@/api/client"
import { ApiError, unwrap } from "@/api/errors"
import {
  dashboardKeys,
  knowledgeKeys,
  proposalKeys,
  threadKeys,
  type ProposalState,
} from "@/api/keys"
import type { components } from "@/api/schema.gen"

export type Proposal = components["schemas"]["Proposal"]
export type ProposalSummary = components["schemas"]["ProposalSummary"]
export type MergeConflict = components["schemas"]["MergeConflict"]
export type MergeChoice = components["schemas"]["MergeChoice"]

const proposalsPage = 50

type KnowledgeProposal = components["schemas"]["KnowledgeProposal"]

function onDashboard<T extends Proposal | ProposalSummary>(
  proposal: T | KnowledgeProposal
): T {
  if (proposal.kind === "knowledge") {
    throw new ApiError(404, "not_found", "This proposal is not on a dashboard")
  }
  return proposal
}

export function proposalQuery(id: string) {
  return queryOptions({
    ...anyProposalQuery(id),
    select: onDashboard<Proposal>,
  })
}

export function anyProposalQuery(id: string) {
  return queryOptions({
    queryKey: proposalKeys.detail(id),
    queryFn: ({ signal }) =>
      api
        .GET("/proposals/{id}", { params: { path: { id } }, signal })
        .then(unwrap),
    staleTime: 10_000,
  })
}

export function dashboardProposalsQuery(
  dashboardId: string,
  state: ProposalState = "open"
) {
  return queryOptions({
    queryKey: proposalKeys.list(dashboardId, state),
    queryFn: ({ signal }) =>
      api
        .GET("/dashboards/{id}/proposals", {
          params: {
            path: { id: dashboardId },
            query: { state, limit: proposalsPage },
          },
          signal,
        })
        .then(unwrap),
    staleTime: 10_000,
  })
}

export function runProposalQuery(dashboardId: string, runId: string) {
  return queryOptions({
    queryKey: proposalKeys.run(dashboardId, runId),
    queryFn: ({ signal }) =>
      api
        .GET("/dashboards/{id}/proposals", {
          params: {
            path: { id: dashboardId },
            query: { state: "all", run_id: runId, limit: 1 },
          },
          signal,
        })
        .then(unwrap),
    staleTime: 10_000,
  })
}

export function useMergeProposal(id: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (input: { revision: number; choices: MergeChoice[] }) =>
      api
        .POST("/proposals/{id}/merge", {
          params: { path: { id } },
          body: {
            revision: input.revision,
            ...(input.choices.length > 0 ? { choices: input.choices } : {}),
          },
        })
        .then(unwrap)
        .then(onDashboard<ProposalSummary>),
    onSuccess: (merged) =>
      Promise.all([
        queryClient.invalidateQueries({ queryKey: proposalKeys.all }),
        queryClient.invalidateQueries({
          queryKey: dashboardKeys.one(merged.dashboard_id),
        }),
        queryClient.invalidateQueries({ queryKey: dashboardKeys.list() }),
        queryClient.invalidateQueries({
          queryKey: threadKeys.list(`proposal:${id}`),
        }),
      ]),
  })
}

export function useDiscardProposal(id: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (reason: string) =>
      api
        .POST("/proposals/{id}/discard", {
          params: { path: { id } },
          body: reason === "" ? {} : { reason },
        })
        .then(unwrap),
    onSuccess: () =>
      Promise.all([
        queryClient.invalidateQueries({ queryKey: proposalKeys.all }),
        queryClient.invalidateQueries({ queryKey: knowledgeKeys.all }),
      ]),
  })
}
