import { CheckIcon, ChevronRightIcon, PauseIcon } from "lucide-react"

import type { ObservebaseRequest } from "@/observebase/queries"
import { ConcludeButton, RunStopButton } from "@/observebase/request-actions"
import { useRunEvents } from "@/observebase/use-run-events"

import { durationText } from "./message-model"
import { useSecondClock } from "./run-duration"
import { answerLineText, isPaused, liveLineText } from "./thread/thread-model"

export function OpenLine({
  text,
  done = false,
  onOpen,
}: {
  text: string
  done?: boolean
  onOpen: (() => void) | undefined
}) {
  const content = (
    <>
      {done ? (
        <CheckIcon aria-hidden="true" className="size-3 text-status-ok" />
      ) : null}
      <span className="min-w-0 text-left wrap-anywhere">{text}</span>
    </>
  )
  if (onOpen === undefined) {
    return (
      <p className="flex items-center gap-1.5 text-xs text-muted-foreground">
        {content}
      </p>
    )
  }
  return (
    <button
      type="button"
      title="Open the run"
      onClick={onOpen}
      className="-ml-1.5 flex min-h-6 items-center gap-1.5 self-start rounded-control px-1.5 text-xs text-muted-foreground outline-none hover:bg-muted hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
    >
      {content}
      <ChevronRightIcon aria-hidden="true" className="size-3 flex-none" />
    </button>
  )
}

export function RunLine({
  kind,
  request,
  onOpen,
}: {
  kind: string
  request: ObservebaseRequest
  onOpen?: (() => void) | undefined
}) {
  return (
    <OpenLine
      text={answerLineText(kind, request)}
      done={request.state === "succeeded"}
      onOpen={onOpen}
    />
  )
}

export function LiveRun({
  request,
  stoppable = true,
  onOpen,
}: {
  request: ObservebaseRequest
  stoppable?: boolean
  onOpen?: (() => void) | undefined
}) {
  useRunEvents(request)
  const paused = isPaused(request)
  const now = useSecondClock(!paused)
  const elapsed =
    paused || request.started_at === null
      ? null
      : durationText(request.started_at, new Date(now).toISOString())
  const line = liveLineText(request)
  const content = (
    <>
      <span className="min-w-0 truncate">{line}</span>
      {elapsed === null ? null : (
        <span className="flex-none text-xs tabular-nums">{elapsed}</span>
      )}
    </>
  )
  return (
    <div
      role="status"
      className="flex min-h-7 min-w-0 items-center gap-2 text-sm text-muted-foreground"
    >
      {paused ? (
        <PauseIcon aria-hidden="true" className="size-3 flex-none" />
      ) : (
        <span
          aria-hidden="true"
          className="size-2 flex-none rounded-full bg-primary motion-safe:animate-pulse"
        />
      )}
      {onOpen === undefined ? (
        <span className="flex min-w-0 items-center gap-2">{content}</span>
      ) : (
        <button
          type="button"
          title="Open the run"
          onClick={onOpen}
          className="flex min-w-0 items-center gap-2 rounded-control text-left outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
        >
          {content}
          <ChevronRightIcon aria-hidden="true" className="size-3 flex-none" />
        </button>
      )}
      <span className="ml-1 flex flex-none gap-1.5 empty:hidden">
        <ConcludeButton request={request} />
        {stoppable ? <RunStopButton request={request} /> : null}
      </span>
    </div>
  )
}
