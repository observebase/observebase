import { lazy, Suspense } from "react"
import { useQueryClient } from "@tanstack/react-query"

import { chatKeys, observebaseKeys } from "@/api/keys"
import {
  useObservebaseRequest,
  type ObservebaseRequest,
} from "@/observebase/queries"
import { StepRerunButton } from "@/observebase/request-actions"

import { rerunWindow } from "./run-panel/run-trace-model"

const ProposeAnswer = lazy(() =>
  import("@/studio/propose-answer").catch(() => ({ default: () => null }))
)

function Actions({
  chatId,
  request,
  onRerun,
}: {
  chatId: string
  request: ObservebaseRequest
  onRerun: ((next: ObservebaseRequest) => void) | undefined
}) {
  const queryClient = useQueryClient()
  const finding = request.finding ?? null
  const window = rerunWindow(request)
  return (
    <>
      {window === null ? null : (
        <StepRerunButton
          request={request}
          label="Re-run"
          window={window}
          look="icon"
          onRerun={(next) => {
            void queryClient.invalidateQueries({
              queryKey: chatKeys.messages(chatId),
            })
            void queryClient.invalidateQueries({
              queryKey: observebaseKeys.request(next.id),
            })
            onRerun?.(next)
          }}
        />
      )}
      {finding === null || !request.scope?.custom_agent ? null : (
        <Suspense>
          <ProposeAnswer chatId={chatId} request={request} />
        </Suspense>
      )}
    </>
  )
}

export function RunMessageActions({
  chatId,
  runId,
  onRerun,
}: {
  chatId: string
  runId: string
  onRerun?: (next: ObservebaseRequest) => void
}) {
  const request = useObservebaseRequest(runId).data
  if (request === undefined) return null
  return <Actions chatId={chatId} request={request} onRerun={onRerun} />
}
