import { roleAtLeast } from "@/lib/roles"
import { useId, useState, type SubmitEvent } from "react"
import { useMutation } from "@tanstack/react-query"
import { useRouteContext } from "@tanstack/react-router"

import { api } from "@/api/client"
import { ApiError, unwrap } from "@/api/errors"
import type { components } from "@/api/schema.gen"
import type { StepAskAdmin } from "@/runs/step-rows"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"

type AgentStep = components["schemas"]["AgentStep"]
type NotChecked = components["schemas"]["FindingNotChecked"]

const maxReasonLength = 200

function reasonProblem(reason: string): string | null {
  if (/[\r\n]/.test(reason)) return "Keep the reason to one line."
  if (Array.from(reason.trim()).length > maxReasonLength) {
    return `Keep the reason to ${maxReasonLength} characters.`
  }
  return null
}

function askedDatasource(
  step: Pick<AgentStep, "query">,
  notChecked: readonly NotChecked[]
): string | null {
  if (step.query !== undefined) return step.query.datasource_uid
  const noAccess = notChecked.filter(
    (item) => item.reason === "no_access" && item.datasource !== null
  )
  return noAccess.length === 1 ? (noAccess[0]?.datasource ?? null) : null
}

export type Sent = "sent" | "readable"

export const sentText: Record<Sent, string> = {
  sent: "Request sent to Admins",
  readable: "You can read this datasource now",
}

export function sentOf(error: unknown): Sent | null {
  if (!(error instanceof ApiError)) return null
  if (error.code === "request_open") return "sent"
  if (error.code === "already_readable") return "readable"
  return null
}

export function useDatasourceAccessRequest(uid: string) {
  return useMutation({
    mutationFn: (text: string) =>
      api
        .POST("/datasources/{uid}/access-requests", {
          params: { path: { uid } },
          body: text.trim() === "" ? {} : { reason: text.trim() },
        })
        .then(unwrap),
  })
}

function AskAdmin({ uid }: { uid: string }) {
  const reasonId = useId()
  const [composing, setComposing] = useState(false)
  const [reason, setReason] = useState("")
  const [sent, setSent] = useState<Sent | null>(null)
  const [failed, setFailed] = useState(false)
  const request = useDatasourceAccessRequest(uid)
  const problem = reasonProblem(reason)

  if (sent !== null) {
    return (
      <span role="status" className="text-13 text-muted-foreground">
        {sentText[sent]}
      </span>
    )
  }
  if (!composing) {
    return (
      <Button
        type="button"
        variant="ghost"
        size="sm"
        onClick={() => setComposing(true)}
      >
        Ask an admin
      </Button>
    )
  }

  function send(event: SubmitEvent) {
    event.preventDefault()
    if (problem !== null || request.isPending) return
    setFailed(false)
    request.mutate(reason, {
      onSuccess: () => setSent("sent"),
      onError: (error) => {
        const outcome = sentOf(error)
        if (outcome === null) setFailed(true)
        else setSent(outcome)
      },
    })
  }

  return (
    <form onSubmit={send} className="flex basis-full flex-col gap-2 pb-1">
      <label htmlFor={reasonId} className="text-xs text-muted-foreground">
        Ask the Admins for read access. Reason (optional)
      </label>
      <Input
        id={reasonId}
        value={reason}
        maxLength={maxReasonLength}
        onChange={(event) => setReason(event.target.value)}
        aria-invalid={problem !== null || undefined}
        autoFocus
      />
      {problem === null ? null : (
        <p className="text-xs text-destructive">{problem}</p>
      )}
      {failed ? (
        <p role="alert" className="text-xs text-destructive">
          The request was not sent. Try again.
        </p>
      ) : null}
      <div className="flex gap-1.5">
        <Button
          type="submit"
          size="sm"
          disabled={problem !== null || request.isPending}
          aria-busy={request.isPending || undefined}
        >
          {request.isPending ? "Sending" : "Send request"}
        </Button>
        <Button
          type="button"
          variant="ghost"
          size="sm"
          onClick={() => {
            setComposing(false)
            setFailed(false)
          }}
        >
          Cancel
        </Button>
      </div>
    </form>
  )
}

export function useAskAdmin(
  notChecked: readonly NotChecked[]
): StepAskAdmin | null {
  const { principal } = useRouteContext({ from: "/_authed" })
  if (roleAtLeast(principal.role, "admin")) return null
  return (step) => {
    const uid = askedDatasource(step, notChecked)
    return uid === null ? null : <AskAdmin key={step.at} uid={uid} />
  }
}
