import {
  infiniteQueryOptions,
  queryOptions,
  useMutation,
  useQueryClient,
  type QueryClient,
} from "@tanstack/react-query"

import { api } from "@/api/client"
import { unwrap, type ProblemTexts } from "@/api/errors"
import { knowledgeKeys, proposalKeys } from "@/api/keys"
import type { components } from "@/api/schema.gen"
import { noCursor } from "@/lib/paging"

import type { KnowledgeFilter } from "./entry"

export type KnowledgeEntry = components["schemas"]["KnowledgeEntry"]
export type KnowledgeSummary = components["schemas"]["KnowledgeSummary"]
export type KnowledgeContent = components["schemas"]["KnowledgeContent"]
export type KnowledgeField = components["schemas"]["KnowledgeField"]
export type KnowledgeProposal = components["schemas"]["KnowledgeProposal"]
export type KnowledgeProposalSummary =
  components["schemas"]["KnowledgeProposalSummary"]
export type KnowledgeChoice = { field: KnowledgeField; take: "ours" | "theirs" }

const pageSize = 50

export function knowledgeListQuery(filter: KnowledgeFilter) {
  return infiniteQueryOptions({
    queryKey: knowledgeKeys.list(filter),
    queryFn: ({ pageParam, signal }) =>
      api
        .GET("/knowledge", {
          params: {
            query: {
              ...(filter.kind === undefined ? {} : { kind: filter.kind }),
              ...(filter.service === undefined
                ? {}
                : { service: filter.service }),
              ...(filter.q === undefined ? {} : { q: filter.q }),
              ...(pageParam === undefined ? {} : { cursor: pageParam }),
              limit: pageSize,
            },
          },
          signal,
        })
        .then(unwrap),
    initialPageParam: noCursor,
    getNextPageParam: (last) => last.next_cursor ?? undefined,
    placeholderData: (previous) => previous,
  })
}

export function knowledgeQuery(id: string) {
  return queryOptions({
    queryKey: knowledgeKeys.detail(id),
    queryFn: ({ signal }) =>
      api
        .GET("/knowledge/{id}", { params: { path: { id } }, signal })
        .then(unwrap),
  })
}

export function waitingKnowledgeQuery(knowledgeId?: string) {
  return infiniteQueryOptions({
    queryKey: knowledgeKeys.waiting(knowledgeId ?? null),
    queryFn: ({ pageParam, signal }) =>
      api
        .GET("/knowledge/proposals", {
          params: {
            query: {
              ...(knowledgeId === undefined
                ? {}
                : { knowledge_id: knowledgeId }),
              ...(pageParam === undefined ? {} : { cursor: pageParam }),
              limit: pageSize,
            },
          },
          signal,
        })
        .then(unwrap),
    initialPageParam: noCursor,
    getNextPageParam: (last) => last.next_cursor ?? undefined,
  })
}

export function refreshKnowledge(queryClient: QueryClient) {
  return Promise.all([
    queryClient.invalidateQueries({ queryKey: knowledgeKeys.all }),
    queryClient.invalidateQueries({ queryKey: proposalKeys.all }),
  ])
}

export function useCreateKnowledge() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (body: KnowledgeContent) =>
      api.POST("/knowledge", { body }).then(unwrap),
    onSuccess: () => refreshKnowledge(queryClient),
  })
}

export function useUpdateKnowledge(id: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (body: Partial<KnowledgeContent> & { version: number }) =>
      api
        .PATCH("/knowledge/{id}", { params: { path: { id } }, body })
        .then(unwrap),
    onSettled: () => refreshKnowledge(queryClient),
  })
}

export function useDeleteKnowledge(id: string, onDeleted: () => void) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: () =>
      api.DELETE("/knowledge/{id}", { params: { path: { id } } }).then(unwrap),
    onSuccess: () => {
      onDeleted()
      queryClient.removeQueries({ queryKey: knowledgeKeys.detail(id) })
      return refreshKnowledge(queryClient)
    },
  })
}

export type KnowledgeSuggestion = Partial<KnowledgeContent> & {
  knowledge_id?: string
  version?: number
  summary?: string
}

export function useSuggestKnowledge() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (body: KnowledgeSuggestion) =>
      api.POST("/knowledge/proposals", { body }).then(unwrap),
    onSettled: () => refreshKnowledge(queryClient),
  })
}

export function useMergeKnowledge(id: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (input: { revision: number; choices: KnowledgeChoice[] }) =>
      api
        .POST("/proposals/{id}/merge", {
          params: { path: { id } },
          body: {
            revision: input.revision,
            ...(input.choices.length > 0
              ? {
                  choices: input.choices.map(({ field, take }) => ({
                    kind: "field" as const,
                    id: field,
                    take,
                  })),
                }
              : {}),
          },
        })
        .then(unwrap),
    onSettled: () => refreshKnowledge(queryClient),
  })
}

export const knowledgeProblems: ProblemTexts = {
  codes: {
    too_many_suggestions:
      "200 suggestions already wait for review. Try again once some are settled.",
    knowledge_changed:
      "Someone changed this entry while you were editing. Sending it again replaces only the parts you changed.",
    provisioned:
      "This entry comes from a file, so it can only be changed in that file.",
  },
  notFound: "This entry is gone.",
}
