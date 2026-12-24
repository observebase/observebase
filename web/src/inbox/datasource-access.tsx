import { useState } from "react"
import { useMutation, useQueryClient } from "@tanstack/react-query"

import { api } from "@/api/client"
import { ApiError, unwrap } from "@/api/errors"
import { datasourceKeys, inboxKeys } from "@/api/keys"
import { Button } from "@/components/ui/button"

import type { InboxItem } from "./inbox-item"

export type Decision = "grant" | "decline"

export function decisionText(decision: Decision, name: string): string {
  return decision === "grant"
    ? `Everyone can read ${name} now.`
    : `Declined. ${name} stays readable by Admins only.`
}

export function decidedText(error: unknown): string {
  if (error instanceof ApiError && error.code === "request_decided") {
    return "Someone already decided this request."
  }
  return error instanceof ApiError
    ? error.message
    : "The decision was not saved."
}

export function DatasourceAccessDecision({
  requestId,
  name,
  onDecided,
}: {
  requestId: string
  name: string
  onDecided?: (decision: Decision) => void
}) {
  const queryClient = useQueryClient()
  const [confirming, setConfirming] = useState(false)
  const [done, setDone] = useState<string | null>(null)
  const decide = useMutation({
    mutationFn: (decision: Decision) =>
      (decision === "grant"
        ? api.POST("/datasource-access-requests/{id}/grant", {
            params: { path: { id: requestId } },
          })
        : api.POST("/datasource-access-requests/{id}/decline", {
            params: { path: { id: requestId } },
          })
      ).then(unwrap),
    onSettled: () => {
      void queryClient.invalidateQueries({ queryKey: inboxKeys.all })
      void queryClient.invalidateQueries({ queryKey: datasourceKeys.all })
    },
  })

  function run(decision: Decision) {
    decide.mutate(decision, {
      onSuccess: () => {
        setDone(decisionText(decision, name))
        onDecided?.(decision)
      },
      onError: (error) => setDone(decidedText(error)),
    })
  }

  if (done !== null) {
    return (
      <p role="status" className="text-xs text-muted-foreground">
        {done}
      </p>
    )
  }
  if (confirming) {
    return (
      <div className="flex flex-wrap items-center gap-1.5">
        <span className="text-xs">
          Granting makes {name} readable by everyone, not only this user.
        </span>
        <Button
          size="xs"
          disabled={decide.isPending}
          onClick={() => run("grant")}
        >
          Open to everyone
        </Button>
        <Button
          size="xs"
          variant="ghost"
          disabled={decide.isPending}
          onClick={() => setConfirming(false)}
        >
          Cancel
        </Button>
      </div>
    )
  }
  return (
    <div className="flex items-center gap-1.5">
      <Button
        size="xs"
        variant="outline"
        disabled={decide.isPending}
        onClick={() => setConfirming(true)}
      >
        Grant
      </Button>
      <Button
        size="xs"
        variant="ghost"
        disabled={decide.isPending}
        onClick={() => run("decline")}
      >
        Decline
      </Button>
    </div>
  )
}

export function DatasourceAccessRow({ item }: { item: InboxItem }) {
  if (item.reason !== "datasource_access" || item.state === "done") return null
  return (
    <div className="pb-2 pl-[3.25rem]">
      <DatasourceAccessDecision
        requestId={item.target.id}
        name={item.target_title ?? "this datasource"}
      />
    </div>
  )
}
