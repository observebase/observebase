import {
  queryOptions,
  useMutation,
  useQueryClient,
} from "@tanstack/react-query"
import { toast } from "sonner"

import { api } from "@/api/client"
import { unwrap } from "@/api/errors"
import { evidencePinKeys } from "@/api/keys"
import type { components } from "@/api/schema.gen"

import type { AddedTarget } from "./pin-capture"

export type EvidencePin = components["schemas"]["EvidencePin"]

export function chatPinsQuery(chatId: string) {
  return queryOptions({
    queryKey: evidencePinKeys.chat(chatId),
    queryFn: ({ signal }) =>
      api
        .GET("/chats/{id}/pins", { params: { path: { id: chatId } }, signal })
        .then(unwrap)
        .then((body) => body.pins),
    staleTime: 30_000,
  })
}

export type PinInput = {
  requestId: string
  evidenceId: string
  target: AddedTarget
}

function targetBody(target: AddedTarget) {
  return target.kind === "dashboard"
    ? { dashboard_id: target.dashboardId, version: target.version }
    : { observation_id: target.observationId, block_id: target.blockId }
}

export function usePinEvidence(chatId: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: ({ requestId, evidenceId, target }: PinInput) =>
      api
        .POST("/chats/{id}/pins", {
          params: { path: { id: chatId } },
          body: {
            request_id: requestId,
            evidence_id: evidenceId,
            ...targetBody(target),
          },
        })
        .then(unwrap),
    onError: () =>
      toast.error(
        "The panel was added, but this chat could not list it as pinned"
      ),
    onSettled: () =>
      queryClient.invalidateQueries({ queryKey: evidencePinKeys.chat(chatId) }),
  })
}
