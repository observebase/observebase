import { Link, useRouteContext } from "@tanstack/react-router"
import { useQuery } from "@tanstack/react-query"

import { RunningFor } from "@/chat/run-duration"
import { phaseLabels, StepTimeline } from "@/chat/step-timeline"
import { announcePaneOpening } from "@/components/dock/dock-focus"
import { namedAgentMark } from "@/lib/author"
import { buildStatusText } from "@/observebase/build"
import {
  isTerminal,
  observebaseRequestQuery,
  type ObservebaseRequest,
} from "@/observebase/queries"
import { CancelRequestButton } from "@/observebase/request-actions"
import { runWords } from "@/observebase/run-words"
import { useRunEvents } from "@/observebase/use-run-events"
import { useSettledRefresh } from "@/observebase/use-settled-refresh"
import { runLink } from "@/lib/links"

import { boxClass, EntryFrame } from "./entry-frame"
import { currentStep, type TimelineEntry } from "./timeline-model"

type Props = {
  entry: Extract<TimelineEntry, { kind: "running" }>
}

function RunningLinkContent({ stepText }: { stepText: string }) {
  return (
    <>
      <svg
        width={13}
        height={13}
        viewBox="0 0 24 24"
        fill="none"
        strokeWidth={2.4}
        strokeLinecap="round"
        aria-hidden="true"
        className="flex-none stroke-foreground motion-safe:animate-spin"
      >
        <path d="M21 12a9 9 0 1 1-6.2-8.6" />
      </svg>
      <span className="min-w-0 flex-1 wrap-anywhere" aria-live="polite">
        {stepText}
      </span>
      <span className="flex-none text-xs text-muted-foreground">
        Details
        <span className="sr-only">
          {" "}
          of the running agent request, opens in a new tab
        </span>
      </span>
    </>
  )
}

function runningStepText(
  status: ObservebaseRequest["status"],
  request: ObservebaseRequest | undefined
): string {
  const canceling = request?.state === "canceling"
  if (request?.build != null || status === "queued" || canceling) {
    return buildStatusText({
      status,
      build: request?.build ?? null,
      failureCode: request?.failure_code ?? null,
      queuePosition: request?.queue_position ?? null,
      canceling,
    })
  }
  const steps = request?.steps ?? []
  const last = steps.at(-1)
  if (request === undefined || last === undefined) return "Starting"
  const text =
    runWords(request) === null ? phaseLabels[last.phase] : last.message
  return `${text}, step ${currentStep(steps)}`
}

export function RunningEntry({ entry }: Props) {
  const { request } = entry
  const { principal } = useRouteContext({ from: "/_authed" })
  const { data } = useQuery(observebaseRequestQuery(request.id))
  useRunEvents(data)
  const agent = data?.scope?.custom_agent?.name ?? "Observer"
  const steps = data?.steps ?? []
  const status = data?.status ?? request.status
  const words = data === undefined ? null : runWords(data)
  useSettledRefresh({
    active: !isTerminal(data),
    status,
    dashboardId: request.dashboard_id,
  })
  const watchable =
    data?.build != null &&
    (data.requested_by.id === principal.id || data.read_only)
  const chatId = data?.chat_id ?? request.id

  return (
    <EntryFrame
      avatar={namedAgentMark(agent)}
      who={agent}
      acting={data === undefined ? null : `Asked by ${data.requested_by.name}`}
      verb="is working on it"
      at={entry.at}
    >
      <div
        className={`${boxClass} flex items-center gap-2 border-dashed hover:bg-muted`}
      >
        <Link
          {...runLink(request.id)}
          target="_blank"
          rel="noopener"
          className="flex min-w-0 flex-1 items-center gap-2 rounded-control no-underline outline-none focus-visible:ring-2 focus-visible:ring-ring"
        >
          <RunningLinkContent stepText={runningStepText(status, data)} />
        </Link>
        {watchable ? (
          <Link
            from="/d/$dashboardId/{-$slug}"
            to="."
            search={(prev) => ({
              ...prev,
              tab: "chat",
              chat: chatId,
              open: undefined,
            })}
            onClick={announcePaneOpening}
            className="flex-none rounded-control text-xs text-muted-foreground outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
          >
            Open chat
          </Link>
        ) : null}
      </div>
      <StepTimeline
        steps={steps}
        working={status === "running"}
        reconnecting={false}
        latest={3}
        liveText={data?.live_text}
        withMessages={words !== null}
      />
      {status === "running" ? (
        <RunningFor startedAt={data?.started_at ?? request.started_at} />
      ) : null}
      {data !== undefined ? (
        <div className="self-start">
          <CancelRequestButton request={data} />
        </div>
      ) : null}
    </EntryFrame>
  )
}
