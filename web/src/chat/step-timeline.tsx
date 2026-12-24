import { Link } from "@tanstack/react-router"
import { useId, useState } from "react"

import { CopyButton } from "@/components/copy-button"
import { StatusIcon } from "@/components/status-label"
import { observationLink, runLink } from "@/lib/links"
import { shortRequestId } from "@/observebase/conversation"
import {
  isSavedAnswerStep,
  timelinePhases,
  type Step,
  type TimelinePhase,
  type ToolCount,
} from "@/observebase/request-model"

export const phaseLabels: Record<Step["phase"], string> = {
  discover: "Discovering",
  lint: "Checking queries",
  query: "Running queries",
  save: "Saving",
  write: "Changing",
  repair: "Repairing",
  ledger: "Updating hypotheses",
  stage: "Investigation stage",
}

export type AnswerTarget = { observationId: string | null; elementId: string }

const noneExpanded: ReadonlySet<string> = new Set()

type Props = {
  answer?: AnswerTarget | undefined
  steps: Step[]
  working: boolean
  reconnecting: boolean
  latest?: number
  liveText?: string | null | undefined
  requestId?: string
  pane?: boolean
  withMessages?: boolean
}

function toolText(tools: readonly ToolCount[]): string {
  return tools
    .map(({ tool, count }) => (count > 1 ? `${tool} ${count}` : tool))
    .join(", ")
}

const stepLinkClass =
  "rounded-sm underline outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"

function showAnswer(elementId: string) {
  const element = document.getElementById(elementId)
  if (element === null) return
  element.scrollIntoView({ block: "start" })
  element.focus({ preventScroll: true })
}

function StepText({
  step,
  answer,
}: {
  step: Step
  answer?: AnswerTarget | undefined
}) {
  const text = step.message
  if (answer === undefined || !isSavedAnswerStep(step)) return text
  if (answer.observationId !== null) {
    return (
      <Link
        {...observationLink(answer.observationId)}
        className={stepLinkClass}
      >
        {text}
      </Link>
    )
  }
  return (
    <button
      type="button"
      onClick={() => showAnswer(answer.elementId)}
      className={stepLinkClass}
    >
      {text}
    </button>
  )
}

function StepMessages({
  id,
  steps,
  answer,
}: {
  id?: string
  steps: Step[]
  answer?: AnswerTarget | undefined
}) {
  return (
    <ul id={id} className="flex flex-col gap-0.5 text-muted-foreground">
      {steps.map((step, index) => (
        <li key={index} className="min-w-0 wrap-anywhere">
          <StepText step={step} answer={answer} />
        </li>
      ))}
    </ul>
  )
}

function RequestIdLine({ id, pane }: { id: string; pane: boolean }) {
  return (
    <div className="flex flex-wrap items-center gap-x-2 text-xs text-muted-foreground">
      <span className="font-mono">Request {shortRequestId(id)}</span>
      <CopyButton size="icon-xs" text={id} label="Copy request ID" />
      {pane ? (
        <Link
          {...runLink(id)}
          target="_blank"
          rel="noopener"
          className="rounded-control outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
        >
          Open in a new tab
        </Link>
      ) : null}
    </div>
  )
}

function PhaseItem({
  run,
  expanded,
  onToggle,
  withMessages,
  answer,
}: {
  run: TimelinePhase
  expanded: boolean
  onToggle: () => void
  withMessages: boolean
  answer?: AnswerTarget | undefined
}) {
  const listId = useId()
  const count = run.steps.length
  const single = count === 1
  const [onlyStep] = run.steps
  const alwaysOpen = run.phase === "save" && !single
  return (
    <li className="flex items-start gap-2 text-13">
      <span className="flex h-[1.45em] items-center">
        <StatusIcon tone={run.errors > 0 ? "warning" : "ok"} />
      </span>
      <span className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="flex min-w-0 flex-wrap gap-x-2">
          <span>
            {phaseLabels[run.phase]}
            {run.errors > 0 ? (
              <span className="sr-only"> needed a fix</span>
            ) : null}
          </span>
          <span className="min-w-0 wrap-anywhere text-muted-foreground">
            {toolText(run.tools)}
          </span>
          {single && withMessages && onlyStep !== undefined ? (
            <span className="min-w-0 wrap-anywhere text-muted-foreground">
              <StepText step={onlyStep} answer={answer} />
            </span>
          ) : null}
          {withMessages && !single && !alwaysOpen ? (
            <button
              type="button"
              aria-expanded={expanded}
              aria-controls={listId}
              onClick={onToggle}
              className="rounded-sm text-muted-foreground underline outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
            >
              {expanded ? `Hide ${count} steps` : `Show ${count} steps`}
            </button>
          ) : null}
        </span>
        {withMessages && (alwaysOpen || (!single && expanded)) ? (
          <StepMessages id={listId} steps={run.steps} answer={answer} />
        ) : null}
      </span>
    </li>
  )
}

export function StepTimeline({
  answer,
  steps,
  working,
  reconnecting,
  latest,
  liveText,
  requestId,
  pane = false,
  withMessages = true,
}: Props) {
  const [expanded, setExpanded] = useState(noneExpanded)
  const [showAll, setShowAll] = useState(false)
  const runs = timelinePhases(steps)
  const clipped = latest !== undefined && !showAll && runs.length > latest
  const shown = clipped ? runs.slice(runs.length - latest) : runs

  function toggle(key: string) {
    setExpanded((current) => {
      const next = new Set(current)
      if (next.has(key)) next.delete(key)
      else next.add(key)
      return next
    })
  }

  return (
    <>
      <ol
        aria-label="Progress"
        aria-live="polite"
        aria-relevant="additions"
        className="flex flex-col gap-1.5 empty:hidden"
      >
        {shown.map((run) => (
          <PhaseItem
            key={run.key}
            run={run}
            expanded={expanded.has(run.key)}
            onToggle={() => toggle(run.key)}
            withMessages={withMessages}
            answer={answer}
          />
        ))}
        {working ? (
          <li className="flex items-center gap-2 text-13">
            <StatusIcon tone="running" />
            <span>Working</span>
          </li>
        ) : null}
        {working && reconnecting ? (
          <li className="pl-[21px] text-13 text-muted-foreground">
            Reconnecting...
          </li>
        ) : null}
      </ol>
      {working && liveText ? (
        <div className="flex max-h-[9em] flex-col justify-end overflow-hidden pl-[21px] text-13 leading-[1.5]">
          <p
            aria-live="off"
            className="text-13 wrap-anywhere whitespace-pre-wrap text-muted-foreground"
          >
            {liveText}
          </p>
        </div>
      ) : null}
      {clipped ? (
        <button
          type="button"
          onClick={() => setShowAll(true)}
          className="self-start rounded-sm text-13 text-muted-foreground underline outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
        >
          Show all steps
        </button>
      ) : null}
      {requestId === undefined ? null : (
        <RequestIdLine id={requestId} pane={pane} />
      )}
    </>
  )
}
