import {
  infiniteQueryOptions,
  queryOptions,
  useMutation,
  useQueryClient,
  type QueryClient,
} from "@tanstack/react-query"

import { api } from "@/api/client"
import { unwrap, type ProblemTexts } from "@/api/errors"
import { knowledgeKeys } from "@/api/keys"
import type { components } from "@/api/schema.gen"
import { noCursor } from "@/lib/paging"

import type { KnowledgeFilter } from "./entry"

export type KnowledgeEntry = components["schemas"]["KnowledgeEntry"]
export type KnowledgeSummary = components["schemas"]["KnowledgeSummary"]
export type KnowledgeContent = components["schemas"]["KnowledgeContent"]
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

export function refreshKnowledge(queryClient: QueryClient) {
  return queryClient.invalidateQueries({ queryKey: knowledgeKeys.all })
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

export const knowledgeProblems: ProblemTexts = {
  codes: {
    knowledge_changed:
      "Someone changed this entry while you were editing. Sending it again replaces only the parts you changed.",
    provisioned:
      "This entry comes from a file, so it can only be changed in that file.",
  },
  notFound: "This entry is gone.",
}
