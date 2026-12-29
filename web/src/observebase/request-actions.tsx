import { useId, useState, type ReactNode } from "react"
import { useQuery } from "@tanstack/react-query"
import { useNavigate } from "@tanstack/react-router"
import { PlayIcon, RefreshCwIcon, SquareIcon } from "lucide-react"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import { Label } from "@/components/ui/label"
import { Textarea } from "@/components/ui/textarea"

import { ApiError, problemText } from "@/api/errors"
import { RerunForm } from "@/runs/rerun-form"
import type { RerunWindow } from "@/runs/step-model"
import { runLink } from "@/lib/links"
import { agentZone } from "@/lib/preferences"
import { cn } from "@/lib/utils"

import { cancelErrorText, continueErrorText, continueNoteError } from "./build"
import {
  observebaseRequestQuery,
  useCancelRequest,
  useConcludeRequest,
  useContinueRequest,
  useRerunRequest,
  useResumeRequest,
  type ObservebaseRequest,
} from "./queries"
import { messageActionClass } from "@/chat/message-action-class"

function runControlErrorText(error: unknown, fallback: string): string {
  return problemText(error, {
    codes: {
      not_concludable: "The investigation is no longer running.",
      not_continuable: "This investigation can no longer be continued.",
      forbidden_role: "Only an Admin can continue a replay.",
    },
    fallback,
  })
}

export function ConcludeButton({
  request,
}: {
  request: Pick<
    ObservebaseRequest,
    "id" | "allowed_actions" | "conclude_requested_at"
  >
}) {
  const conclude = useConcludeRequest(request.id)
  const asked = request.conclude_requested_at !== null || conclude.isSuccess
  if (!request.allowed_actions.includes("conclude") && !asked) return null
  return (
    <Button
      variant="outline"
      size="xs"
      disabled={asked || conclude.isPending}
      aria-busy={conclude.isPending}
      onClick={() =>
        conclude.mutate(undefined, {
          onError: (error) =>
            toast.error(
              runControlErrorText(
                error,
                "The investigation could not conclude."
              )
            ),
        })
      }
    >
      {asked ? "Concluding" : "Conclude now"}
    </Button>
  )
}

export function ConcludeStoppedButton({
  request,
  onConcluded,
}: {
  request: Pick<ObservebaseRequest, "id" | "allowed_actions">
  onConcluded: (next: ObservebaseRequest) => void
}) {
  const conclude = useConcludeRequest(request.id)
  if (!request.allowed_actions.includes("conclude")) return null
  return (
    <Button
      size="sm"
      disabled={conclude.isPending}
      aria-busy={conclude.isPending}
      onClick={() =>
        conclude.mutate(undefined, {
          onSuccess: onConcluded,
          onError: (error) =>
            toast.error(
              runControlErrorText(
                error,
                "The investigation could not conclude."
              )
            ),
        })
      }
    >
      Conclude with what it has
    </Button>
  )
}

export function ContinueButton({
  request,
  onContinued,
}: {
  request: Pick<ObservebaseRequest, "id" | "allowed_actions"> & {
    kind?: ObservebaseRequest["kind"] | undefined
  }
  onContinued: (next: ObservebaseRequest) => void
}) {
  const proceed = useContinueRequest(request.id)
  if (
    request.kind !== "investigate" ||
    !request.allowed_actions.includes("continue")
  ) {
    return null
  }
  return (
    <Button
      variant="outline"
      size="sm"
      disabled={proceed.isPending}
      aria-busy={proceed.isPending}
      onClick={() =>
        proceed.mutate(
          {},
          {
            onSuccess: onContinued,
            onError: (error) =>
              toast.error(
                runControlErrorText(
                  error,
                  "The investigation could not be continued."
                )
              ),
          }
        )
      }
    >
      Continue
    </Button>
  )
}

export function ResumeButton({
  request,
  onResumed,
}: {
  request: Pick<ObservebaseRequest, "id" | "allowed_actions">
  onResumed: (next: ObservebaseRequest) => void
}) {
  const resume = useResumeRequest(request.id)
  if (!request.allowed_actions.includes("resume")) return null
  return (
    <Button
      variant="outline"
      size="sm"
      disabled={resume.isPending}
      aria-busy={resume.isPending}
      onClick={() =>
        resume.mutate(undefined, {
          onSuccess: onResumed,
          onError: (error) =>
            toast.error(
              runControlErrorText(error, "The run could not resume.")
            ),
        })
      }
    >
      <PlayIcon aria-hidden="true" />
      Resume
    </Button>
  )
}

export function RerunControl({
  request,
  admin,
  onRerun,
}: {
  request: Pick<
    ObservebaseRequest,
    "id" | "allowed_actions" | "from" | "to" | "as_of" | "scope"
  >
  admin: boolean
  onRerun: (next: ObservebaseRequest) => void
}) {
  const [open, setOpen] = useState(false)
  const rerun = useRerunRequest(request.id)
  if (!request.allowed_actions.includes("rerun")) return null
  if (!open) {
    return (
      <Button
        variant="outline"
        size="sm"
        className="self-start"
        aria-expanded={false}
        onClick={() => {
          rerun.reset()
          setOpen(true)
        }}
      >
        Re-run
      </Button>
    )
  }
  return (
    <RerunForm
      request={request}
      admin={admin}
      pending={rerun.isPending}
      problem={rerun.error}
      onCancel={() => setOpen(false)}
      onSubmit={(input) =>
        rerun.mutate(input, {
          onSuccess: (next) => {
            setOpen(false)
            onRerun(next)
          },
        })
      }
    />
  )
}

export function StepRerunButton({
  request,
  label,
  window,
  quiet = false,
  look = "text",
  onRerun,
}: {
  request: Pick<
    ObservebaseRequest,
    "id" | "allowed_actions" | "scope" | "requested_by"
  >
  label: string
  window: RerunWindow
  quiet?: boolean
  look?: "text" | "icon" | "header"
  onRerun: (next: ObservebaseRequest) => void
}) {
  const navigate = useNavigate()
  const rerun = useRerunRequest(request.id)
  if (!request.allowed_actions.includes("rerun")) return null
  const icon = look === "icon"
  function afterRerun(next: ObservebaseRequest) {
    if (next.requested_by.id === request.requested_by.id) onRerun(next)
    else void navigate(runLink(next.id))
  }
  return (
    <Button
      type="button"
      variant={quiet || icon ? "ghost" : "outline"}
      size={icon ? "icon-sm" : "sm"}
      aria-label={icon ? label : undefined}
      title={icon ? label : undefined}
      className={icon ? messageActionClass : undefined}
      disabled={rerun.isPending}
      aria-busy={rerun.isPending}
      onClick={() =>
        rerun.mutate(
          {
            from: window.from,
            to: window.to,
            timeZone: request.scope?.time_zone ?? agentZone(undefined),
          },
          {
            onSuccess: afterRerun,
            onError: (error) =>
              toast.error(
                problemText(error, {
                  fallback: "The question could not be asked again.",
                })
              ),
          }
        )
      }
    >
      {look === "text" ? null : <RefreshCwIcon aria-hidden="true" />}
      {icon ? null : label}
    </Button>
  )
}

function useCancelRun(id: string) {
  const cancel = useCancelRequest(id)
  function run() {
    cancel.mutate(undefined, {
      onError: (error) => {
        const finished =
          error instanceof ApiError && error.code === "request_finished"
        if (!finished) toast.error(cancelErrorText(error))
      },
    })
  }
  return { pending: cancel.isPending, run }
}

export function CancelRequestButton({
  request,
}: {
  request: Pick<ObservebaseRequest, "id" | "can_cancel" | "state">
}) {
  const cancel = useCancelRun(request.id)
  if (!request.can_cancel) return null
  const canceling = request.state === "canceling" || cancel.pending
  return (
    <Button
      variant="outline"
      size="sm"
      disabled={canceling}
      aria-busy={cancel.pending}
      onClick={cancel.run}
    >
      {canceling ? "Canceling" : "Cancel run"}
    </Button>
  )
}

export function CancelWaitingButton({
  request,
}: {
  request: Pick<ObservebaseRequest, "id" | "can_cancel" | "state">
}) {
  const cancel = useCancelRun(request.id)
  if (!request.can_cancel) return null
  const canceling = request.state === "canceling" || cancel.pending
  return (
    <Button
      type="button"
      variant="outline"
      size="xs"
      disabled={canceling}
      aria-busy={cancel.pending}
      onClick={cancel.run}
    >
      {canceling ? "Canceling" : "Cancel"}
    </Button>
  )
}

export function RunStopButton({
  request,
}: {
  request: Pick<ObservebaseRequest, "id" | "can_cancel" | "state">
}) {
  const cancel = useCancelRun(request.id)
  if (!request.can_cancel) return null
  const stopping = request.state === "canceling" || cancel.pending
  return (
    <Button
      type="button"
      variant="outline"
      size="sm"
      disabled={stopping}
      aria-busy={cancel.pending}
      onClick={cancel.run}
    >
      <SquareIcon aria-hidden="true" />
      {stopping ? "Stopping" : "Stop"}
    </Button>
  )
}

export function StopRequestButton({
  requestId,
  variant = "icon",
  className,
  fallback = null,
}: {
  requestId: string
  variant?: "icon" | "text"
  className?: string | undefined
  fallback?: ReactNode
}) {
  const request = useQuery(observebaseRequestQuery(requestId)).data
  const cancel = useCancelRun(requestId)
  if (request === undefined || !request.can_cancel) return fallback
  const stopping = request.state === "canceling" || cancel.pending
  if (variant === "text") {
    return (
      <Button
        type="button"
        variant="outline"
        size="xs"
        disabled={stopping}
        aria-busy={cancel.pending}
        onClick={cancel.run}
      >
        {stopping ? "Stopping" : "Stop"}
      </Button>
    )
  }
  return (
    <Button
      type="button"
      variant="secondary"
      size="icon"
      className={cn("size-8", className)}
      aria-label={stopping ? "Stopping" : "Stop the run"}
      title={stopping ? "Stopping" : "Stop"}
      disabled={stopping}
      aria-busy={cancel.pending}
      onClick={cancel.run}
    >
      <SquareIcon aria-hidden="true" className="size-3 fill-current" />
    </Button>
  )
}

export function SendQueuedNowButton({ requestId }: { requestId: string }) {
  const request = useQuery(observebaseRequestQuery(requestId)).data
  const cancel = useCancelRun(requestId)
  if (request === undefined || !request.can_cancel) return null
  const stopping = request.state === "canceling" || cancel.pending
  return (
    <Button
      type="button"
      variant="ghost"
      size="xs"
      className="text-muted-foreground"
      title="Stop the current answer and send this"
      disabled={stopping}
      aria-busy={cancel.pending}
      onClick={cancel.run}
    >
      {stopping ? "Sending" : "Send now"}
    </Button>
  )
}

export function ContinueBuildButton({
  request,
  onContinued,
}: {
  request: Pick<ObservebaseRequest, "id" | "allowed_actions"> & {
    kind?: ObservebaseRequest["kind"] | undefined
  }
  onContinued: (next: ObservebaseRequest) => void
}) {
  const [open, setOpen] = useState(false)
  const [note, setNote] = useState("")
  const noteId = useId()
  const errorId = useId()
  const proceed = useContinueRequest(request.id)
  const allowed =
    request.kind !== "investigate" &&
    request.allowed_actions.includes("continue")
  if (!allowed) return null
  const noteError = continueNoteError(note)
  const busy = proceed.isPending

  function close() {
    setOpen(false)
    setNote("")
  }

  return (
    <div className="flex w-full max-w-xl flex-col items-start gap-2 sm:w-auto">
      <Button
        variant="outline"
        size="sm"
        aria-expanded={open}
        disabled={busy}
        onClick={() => (open ? close() : setOpen(true))}
      >
        Continue
      </Button>
      {open ? (
        <form
          className="flex w-full flex-col gap-2"
          onSubmit={(event) => {
            event.preventDefault()
            if (noteError !== null || busy) return
            proceed.mutate(
              { note },
              {
                onSuccess: (next) => {
                  close()
                  onContinued(next)
                },
                onError: (error) => toast.error(continueErrorText(error)),
              }
            )
          }}
        >
          <Label htmlFor={noteId}>Note for the agent (optional)</Label>
          <Textarea
            id={noteId}
            value={note}
            onChange={(event) => setNote(event.target.value)}
            aria-invalid={noteError !== null}
            aria-describedby={noteError === null ? undefined : errorId}
            disabled={busy}
          />
          {noteError !== null ? (
            <p id={errorId} role="alert" className="text-destructive">
              {noteError}
            </p>
          ) : null}
          <div className="flex flex-wrap items-center gap-2">
            <Button
              type="submit"
              size="sm"
              disabled={noteError !== null || busy}
              aria-busy={busy}
            >
              {busy ? "Continuing" : "Continue build"}
            </Button>
            <Button
              type="button"
              variant="outline"
              size="sm"
              disabled={busy}
              onClick={close}
            >
              Cancel
            </Button>
          </div>
        </form>
      ) : null}
    </div>
  )
}
