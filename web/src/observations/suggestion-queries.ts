import {
  queryOptions,
  useMutation,
  useQueryClient,
} from "@tanstack/react-query"

import { api } from "@/api/client"
import { ApiError, problemText, unwrap } from "@/api/errors"
import { observationKeys } from "@/api/keys"
import type { components } from "@/api/schema.gen"

import { BlockVersionConflict, unwrapBlockWrite } from "./errors"
import {
  refetchObservation,
  removeBlockFromCache,
  writeBlock,
  type Block,
} from "./queries"

type Schemas = components["schemas"]

export type Suggestion = Schemas["ObservationSuggestion"]

export type Decision = Suggestion["allowed_actions"][number]

export const noSuggestions: readonly Suggestion[] = []

export function suggestionsQuery(id: string) {
  return queryOptions({
    queryKey: observationKeys.suggestions(id),
    queryFn: ({ signal }): Promise<readonly Suggestion[]> =>
      api
        .GET("/observations/{id}/suggestions", {
          params: { path: { id } },
          signal,
        })
        .then(unwrap)
        .then(({ suggestions }) =>
          suggestions.length === 0 ? noSuggestions : suggestions
        ),
  })
}

export function useSuggestChange(id: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: ({
      blockId,
      ...body
    }: { blockId: string } & Schemas["SuggestObservationChangeRequest"]) =>
      api
        .POST("/blocks/{id}/suggestions", {
          params: { path: { id: blockId } },
          body,
        })
        .then(unwrapBlockWrite)
        .then(({ suggestion }) => suggestion),
    onError: (error) => {
      if (error instanceof BlockVersionConflict) {
        writeBlock(queryClient, id, error.current)
      }
    },
    onSettled: () =>
      queryClient.invalidateQueries({
        queryKey: observationKeys.suggestions(id),
      }),
  })
}

async function decide(
  suggestionId: string,
  decision: Decision
): Promise<Block | null> {
  const params = { path: { id: suggestionId } }
  if (decision === "accept") {
    const { block } = await api
      .POST("/suggestions/{id}/accept", { params })
      .then(unwrapBlockWrite)
    return block
  }
  await api
    .POST(
      decision === "reject"
        ? "/suggestions/{id}/reject"
        : "/suggestions/{id}/withdraw",
      { params }
    )
    .then(unwrap)
  return null
}

export function useDecideSuggestion({
  id,
  observation_id: observationId,
  block_id: blockId,
}: Suggestion) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (decision: Decision) => decide(id, decision),
    onSuccess: (block, decision) => {
      if (decision !== "accept") return
      if (block === null) {
        removeBlockFromCache(queryClient, observationId, blockId)
      } else writeBlock(queryClient, observationId, block)
    },
    onError: (error) => {
      if (error instanceof BlockVersionConflict) {
        writeBlock(queryClient, observationId, error.current)
      }
    },
    onSettled: async () => {
      await Promise.all([
        queryClient.invalidateQueries({
          queryKey: observationKeys.suggestions(observationId),
        }),
        refetchObservation(queryClient, observationId),
      ])
    },
  })
}

export function decisionProblem(error: unknown): string {
  if (error instanceof ApiError && error.code === "version_conflict") {
    return error instanceof BlockVersionConflict
      ? "The block changed after this was suggested. The page shows its current text."
      : "The block is not on the page any more, so this cannot be accepted."
  }
  return problemText(error)
}
