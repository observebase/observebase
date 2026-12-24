import { useQueryClient } from "@tanstack/react-query"
import { CheckIcon } from "lucide-react"

import { chatKeys, observebaseKeys } from "@/api/keys"
import { sameWindow } from "@/runs/step-model"
import { Button } from "@/components/ui/button"
import type { ObservebaseRequest } from "@/observebase/queries"
import { RunStopButton, StepRerunButton } from "@/observebase/request-actions"

import { threadActions } from "./thread-model"
import { useSetThreadResolved, type ThreadState } from "./use-thread"

export function useThreadControls(
  chatId: string,
  threadId: string,
  state: ThreadState
) {
  const queryClient = useQueryClient()
  const setResolved = useSetThreadResolved(chatId, threadId)
  const { root, request, sharedThread } = state
  const none = { stop: false, resolve: false, reopen: false, rerun: false }
  const offered =
    root === undefined ? none : threadActions(root, request, sharedThread)
  const actions = state.readOnly ? { ...none, stop: offered.stop } : offered
  return {
    actions,
    pending: setResolved.isPending,
    resolve: () => setResolved.mutate(true),
    reopen: () => setResolved.mutate(false),
    afterRerun: (next: ObservebaseRequest) => {
      void queryClient.invalidateQueries({
        queryKey: chatKeys.messages(chatId),
      })
      void queryClient.invalidateQueries({
        queryKey: chatKeys.thread(chatId, threadId),
      })
      void queryClient.invalidateQueries({
        queryKey: observebaseKeys.request(next.id),
      })
    },
  }
}

export type ThreadControls = ReturnType<typeof useThreadControls>

export function ResolveButton({
  controls,
  size,
}: {
  controls: ThreadControls
  size: "sm" | "default"
}) {
  const { actions } = controls
  if (!actions.resolve && !actions.reopen) return null
  return (
    <Button
      type="button"
      variant="outline"
      size={size}
      disabled={controls.pending}
      onClick={actions.resolve ? controls.resolve : controls.reopen}
    >
      <CheckIcon aria-hidden="true" />
      {actions.resolve ? "Resolve" : "Reopen"}
    </Button>
  )
}

export function ThreadActionButtons({
  request,
  controls,
}: {
  request: ObservebaseRequest | undefined
  controls: ThreadControls
}) {
  const window = request === undefined ? null : sameWindow(request)
  return (
    <>
      {request === undefined || !controls.actions.stop ? null : (
        <RunStopButton request={request} />
      )}
      <ResolveButton controls={controls} size="default" />
      {request === undefined ||
      window === null ||
      !controls.actions.rerun ? null : (
        <StepRerunButton
          request={request}
          label="Re-run"
          window={window}
          quiet
          onRerun={controls.afterRerun}
        />
      )}
    </>
  )
}
