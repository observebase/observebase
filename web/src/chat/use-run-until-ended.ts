import { useEffect } from "react"
import { useQueryClient } from "@tanstack/react-query"

import { chatKeys } from "@/api/keys"
import {
  useObservebaseRequest,
  type ObservebaseRequest,
} from "@/observebase/queries"

import { watchRun } from "./arrival"
import { isWorking } from "./chat-messages"

export function useRunUntilEnded(
  chatId: string,
  runId: string
): ObservebaseRequest | null {
  const request = useObservebaseRequest(runId).data
  const queryClient = useQueryClient()
  const ended = request !== undefined && !isWorking(request.state)
  useEffect(() => {
    watchRun(runId)
  }, [runId])
  useEffect(() => {
    if (ended) {
      void queryClient.invalidateQueries({ queryKey: chatKeys.detail(chatId) })
    }
  }, [ended, chatId, queryClient])
  return request === undefined || ended ? null : request
}
