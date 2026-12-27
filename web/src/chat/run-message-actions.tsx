import { lazy, Suspense } from "react"
import { useQueryClient } from "@tanstack/react-query"
import { Link, useNavigate, useRouteContext } from "@tanstack/react-router"
import { BookmarkCheckIcon, BookmarkPlusIcon } from "lucide-react"
import { toast } from "sonner"

import { chatKeys, observebaseKeys } from "@/api/keys"
import { Button, buttonVariants } from "@/components/ui/button"
import { observationLink } from "@/lib/links"
import { cn } from "@/lib/utils"
import {
  useObservebaseRequest,
  useSaveAnswer,
  type ObservebaseRequest,
} from "@/observebase/queries"
import { StepRerunButton } from "@/observebase/request-actions"
import { maySaveAnswer } from "@/observebase/save-answer-access"

import { rerunWindow } from "./run-panel/run-trace-model"
import { messageActionClass } from "./message-action-class"

const ProposeAnswer = lazy(() =>
  import("@/studio/propose-answer").catch(() => ({ default: () => null }))
)

function SaveAnswer({ requestId }: { requestId: string }) {
  const navigate = useNavigate()
  const save = useSaveAnswer(requestId)
  const busy = save.isPending || save.isSuccess
  return (
    <Button
      type="button"
      size="icon-sm"
      aria-label="Save as observation"
      title="Save as observation"
      className={messageActionClass}
      disabled={busy}
      aria-busy={busy}
      onClick={() =>
        save.mutate(undefined, {
          onSuccess: (saved) =>
            void navigate(observationLink(saved.observation_id)),
          onError: () => toast.error("The observation could not be saved"),
        })
      }
    >
      <BookmarkPlusIcon aria-hidden="true" />
    </Button>
  )
}

function SavedAnswer({ observationId }: { observationId: string }) {
  return (
    <Link
      {...observationLink(observationId)}
      aria-label="Open the observation"
      title="Open the observation"
      className={cn(buttonVariants({ size: "icon-sm" }), messageActionClass)}
    >
      <BookmarkCheckIcon aria-hidden="true" />
    </Link>
  )
}

function Actions({
  chatId,
  request,
}: {
  chatId: string
  request: ObservebaseRequest
}) {
  const { principal } = useRouteContext({ from: "/_authed" })
  const queryClient = useQueryClient()
  const finding = request.finding ?? null
  const saves = maySaveAnswer(request, principal)
  const window = rerunWindow(request)
  return (
    <>
      {finding === null ? null : finding.observation_id !== null ? (
        <SavedAnswer observationId={finding.observation_id} />
      ) : saves ? (
        <SaveAnswer requestId={request.id} />
      ) : null}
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
}: {
  chatId: string
  runId: string
}) {
  const request = useObservebaseRequest(runId).data
  if (request === undefined) return null
  return <Actions chatId={chatId} request={request} />
}
