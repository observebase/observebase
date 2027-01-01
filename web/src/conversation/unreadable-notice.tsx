import { useRef, useState } from "react"
import { flushSync } from "react-dom"

import {
  sentOf,
  sentText,
  useCancelDatasourceAccessRequest,
  useDatasourceAccessRequest,
  type Sent,
} from "@/chat/ask-admin"
import { Button } from "@/components/ui/button"
import { ApiError, problemText } from "@/api/errors"

import type { ThingToken } from "./tokens"

function isClosed(error: unknown): boolean {
  return (
    error instanceof ApiError &&
    (error.status === 404 || error.code === "request_decided")
  )
}

function AskForAccess({ uid }: { uid: string }) {
  const request = useDatasourceAccessRequest(uid)
  const [sent, setSent] = useState<Sent | null>(null)
  const [failed, setFailed] = useState(false)
  const cancel = useCancelDatasourceAccessRequest()
  const requestId = request.data?.id
  const askButton = useRef<HTMLButtonElement>(null)

  function askAgain() {
    cancel.reset()
    flushSync(() => setSent(null))
    askButton.current?.focus()
  }

  if (sent !== null) {
    return (
      <>
        <span role="status">{sentText[sent]}</span>
        {requestId === undefined ? null : (
          <Button
            type="button"
            variant="link"
            size="xs"
            className="h-auto p-0 text-xs text-status-warning underline"
            disabled={cancel.isPending}
            onClick={() =>
              cancel.mutate(requestId, {
                onSuccess: askAgain,
                onError: (error) => {
                  if (isClosed(error)) askAgain()
                },
              })
            }
          >
            Cancel the request
          </Button>
        )}
        {cancel.isError ? (
          <span role="alert">
            {problemText(cancel.error, {
              fallback: "The request was not canceled.",
            })}
          </span>
        ) : null}
      </>
    )
  }
  return (
    <>
      <Button
        ref={askButton}
        type="button"
        variant="link"
        size="xs"
        className="h-auto p-0 text-xs text-status-warning underline"
        disabled={request.isPending}
        onClick={() => {
          setFailed(false)
          request.mutate("", {
            onSuccess: () => setSent("sent"),
            onError: (error) => {
              const outcome = sentOf(error)
              if (outcome === null) setFailed(true)
              else setSent(outcome)
            },
          })
        }}
      >
        Ask for access
      </Button>
      {failed ? (
        <span role="alert">The request was not sent. Try again.</span>
      ) : null}
    </>
  )
}

function datasourceOf(token: ThingToken): string | null {
  if (token.thing.kind === "datasource") return token.thing.id
  return token.thing.datasource ?? null
}

export function UnreadableNotice({
  tokens,
  onRemove,
}: {
  tokens: readonly ThingToken[]
  onRemove: (token: ThingToken) => void
}) {
  const token = tokens[0]
  if (token === undefined) return null
  const uid = datasourceOf(token)
  return (
    <p className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-status-warning">
      <span>You can&apos;t read {token.thing.name}.</span>
      {uid === null ? null : <AskForAccess key={uid} uid={uid} />}
      <Button
        type="button"
        variant="link"
        size="xs"
        className="h-auto p-0 text-xs text-status-warning underline"
        onClick={() => onRemove(token)}
      >
        Remove it
      </Button>
    </p>
  )
}
