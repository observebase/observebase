import {
  useId,
  useRef,
  useState,
  type FocusEvent,
  type ReactElement,
  type ReactNode,
} from "react"
import { PreviewCard } from "@base-ui/react/preview-card"
import { useQuery } from "@tanstack/react-query"
import {
  CheckIcon,
  CircleAlertIcon,
  GitBranchIcon,
  MessageCircleIcon,
  TriangleAlertIcon,
} from "lucide-react"

import { announcePaneOpening } from "@/components/dock/dock-focus"
import { popupClass, popupSideOffset } from "@/components/ui/popup"
import { cn } from "@/lib/utils"
import { observebaseRequestQuery } from "@/observebase/queries"
import { RunStopButton } from "@/observebase/request-actions"
import { useRunEvents } from "@/observebase/use-run-events"

import { durationText } from "../message-model"
import { useSecondClock } from "../run-duration"
import { threadLineAttribute } from "./thread-line-element"
import type { ThreadLineState } from "./thread-line-state"
import {
  answerLineText,
  costText,
  isPaused,
  liveLineText,
  threadWorking,
} from "./thread-model"

const openDelayMs = 300

const stateNames: Record<ThreadLineState, string | null> = {
  working: "Working",
  waiting: null,
  done: "Done",
  proposal: null,
  failed: null,
  idle: null,
}

export function StateMark({ state }: { state: ThreadLineState }) {
  switch (state) {
    case "working":
      return (
        <span aria-hidden="true" className="flex flex-none gap-[3px]">
          {["", "[animation-delay:200ms]", "[animation-delay:400ms]"].map(
            (delay) => (
              <span
                key={delay}
                className={cn(
                  "size-1 rounded-full bg-primary motion-safe:animate-pulse",
                  delay
                )}
              />
            )
          )}
        </span>
      )
    case "waiting":
      return (
        <TriangleAlertIcon
          aria-hidden="true"
          className="size-3.5 flex-none text-status-warning"
        />
      )
    case "done":
      return (
        <CheckIcon
          aria-hidden="true"
          className="size-3.5 flex-none text-status-ok"
        />
      )
    case "proposal":
      return (
        <GitBranchIcon
          aria-hidden="true"
          className="size-3.5 flex-none text-primary"
        />
      )
    case "failed":
      return (
        <CircleAlertIcon
          aria-hidden="true"
          className="size-3.5 flex-none text-status-critical"
        />
      )
    case "idle":
      return null
  }
}

const wordsClass: Record<ThreadLineState, string> = {
  working: "text-muted-foreground",
  waiting: "text-status-warning",
  done: "text-muted-foreground",
  proposal: "text-muted-foreground",
  failed: "text-status-critical",
  idle: "text-muted-foreground",
}

function RunDetails({ runId, stopAll }: { runId: string; stopAll: ReactNode }) {
  const request = useQuery({
    ...observebaseRequestQuery(runId),
    retry: false,
  }).data
  useRunEvents(request)
  const working = threadWorking(request)
  const paused = isPaused(request)
  const now = useSecondClock(working && !paused)
  if (request === undefined) return null
  const cost = costText(request)
  if (!working) {
    return (
      <p className="text-muted-foreground">
        {[answerLineText(request.kind, request), cost]
          .filter((part) => part !== null)
          .join(" · ")}
      </p>
    )
  }
  const spent = [
    paused
      ? null
      : durationText(request.started_at, new Date(now).toISOString()),
    cost === null ? null : `${cost} so far`,
  ].filter((part) => part !== null)
  return (
    <>
      <p className="line-clamp-2 wrap-anywhere">{liveLineText(request)}</p>
      <div className="flex min-h-7 flex-wrap items-center gap-2">
        <span className="mr-auto text-xs text-muted-foreground tabular-nums">
          {spent.join(" · ")}
        </span>
        <RunStopButton request={request} />
        {request.can_cancel ? stopAll : null}
      </div>
    </>
  )
}

export type ThreadLineProps = {
  threadId: string
  title: string
  label: string
  state: ThreadLineState
  words: string | null
  open: boolean
  trigger: ReactElement | null
  runId: string | null
  note?: string | null
  stopAll?: ReactNode
}

function LineContent({
  stateId,
  title,
  state,
  words,
  open,
}: Pick<ThreadLineProps, "title" | "state" | "words" | "open"> & {
  stateId: string
}) {
  const strong = state === "working" || state === "waiting"
  return (
    <>
      <MessageCircleIcon aria-hidden="true" className="size-3.5 flex-none" />
      <span
        className={cn(
          "min-w-0 truncate",
          !open && strong && "font-medium text-foreground"
        )}
      >
        {title}
      </span>
      <span
        id={stateId}
        className="flex min-w-0 flex-none items-center gap-1 text-xs"
      >
        <StateMark state={state} />
        {stateNames[state] === null ? null : (
          <span className="sr-only">{stateNames[state]}</span>
        )}
        {words === null ? null : (
          <span className={cn(!open && wordsClass[state])}>{words}</span>
        )}
      </span>
    </>
  )
}

export function ThreadLine({
  threadId,
  title,
  label,
  state,
  words,
  open,
  trigger,
  runId,
  note = null,
  stopAll = null,
}: ThreadLineProps) {
  const stateId = useId()
  const frame = useRef<HTMLDivElement>(null)
  const [detailed, setDetailed] = useState(false)
  const content = (
    <LineContent
      stateId={stateId}
      title={title}
      state={state}
      words={words}
      open={open}
    />
  )
  const lineClass = cn(
    "flex h-[26px] max-w-full min-w-0 items-center gap-1.5 rounded-control px-[7px] text-13",
    open
      ? "bg-primary-container font-medium text-on-primary-container"
      : "text-muted-foreground"
  )
  const closeWhenFocusLeaves = (event: FocusEvent<HTMLDivElement>) => {
    const next = event.relatedTarget
    if (next instanceof Node && !event.currentTarget.contains(next)) {
      setDetailed(false)
    }
  }
  return (
    <div
      ref={frame}
      onBlur={closeWhenFocusLeaves}
      className="relative mt-1 flex max-w-full min-w-0 pl-3.5"
    >
      <span
        aria-hidden="true"
        className="absolute -top-[3px] left-[3px] h-4 w-[9px] rounded-bl-lg border-b-[1.5px] border-l-[1.5px] border-ghost"
      />
      {trigger === null ? (
        <span className={lineClass}>{content}</span>
      ) : (
        <PreviewCard.Root open={detailed} onOpenChange={setDetailed}>
          <PreviewCard.Trigger
            {...{ [threadLineAttribute]: threadId }}
            render={trigger}
            delay={openDelayMs}
            aria-label={label}
            aria-describedby={stateId}
            aria-current={open ? "true" : undefined}
            onClick={announcePaneOpening}
            className={cn(
              lineClass,
              "outline-none focus-visible:ring-2 focus-visible:ring-ring",
              !open && "hover:bg-muted"
            )}
          >
            {content}
          </PreviewCard.Trigger>
          <PreviewCard.Portal container={frame}>
            <PreviewCard.Positioner
              align="start"
              positionMethod="fixed"
              sideOffset={popupSideOffset}
              className="isolate z-50"
            >
              <PreviewCard.Popup
                role="group"
                aria-label={`About ${title}`}
                className={cn(
                  popupClass,
                  "flex w-[330px] max-w-(--available-width) flex-col gap-1.5 px-3.5 py-3 text-13 shadow-md"
                )}
              >
                <p className="flex items-center gap-2 font-semibold">
                  {state === "working" ? (
                    <span
                      aria-hidden="true"
                      className="size-2 flex-none rounded-full bg-primary motion-safe:animate-pulse"
                    />
                  ) : null}
                  <span className="min-w-0 wrap-anywhere">{title}</span>
                </p>
                {runId === null ? null : (
                  <RunDetails runId={runId} stopAll={stopAll} />
                )}
                {note === null ? null : (
                  <p className="text-xs text-muted-foreground">{note}</p>
                )}
              </PreviewCard.Popup>
            </PreviewCard.Positioner>
          </PreviewCard.Portal>
        </PreviewCard.Root>
      )}
    </div>
  )
}
