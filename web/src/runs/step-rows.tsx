import { Link } from "@tanstack/react-router"
import {
  CheckIcon,
  ChevronDownIcon,
  ClockIcon,
  ExternalLinkIcon,
  LockIcon,
  PlugIcon,
  TriangleAlertIcon,
  XIcon,
} from "lucide-react"
import { useEffect, useId, useState, type ReactNode } from "react"

import type { components } from "@/api/schema.gen"
import { CopyButton } from "@/components/copy-button"
import { buttonVariants } from "@/components/ui/button"
import { datasourceTypeOf, useDatasources } from "@/datasources/queries"
import { formatRunDuration } from "@/chat/turn-model"
import { cn } from "@/lib/utils"
import { StepRerunButton } from "@/observebase/request-actions"
import type { ObservebaseRequest } from "@/observebase/queries"

import { useRailRoute } from "./evidence-context"
import {
  durationText,
  evidenceElementId,
  evidenceLabel,
  queryResultText,
  type StepTally,
  type TickKind,
} from "./run-record"
import { stepExploreTarget, type StepRange } from "./step-explore"
import {
  narrowerWindow,
  sameWindow,
  stepProblem,
  stepTitle,
  widerWindow,
  type StepAction,
  type StepProblem,
} from "./step-model"

type AgentStep = components["schemas"]["AgentStep"]
type NotChecked = components["schemas"]["FindingNotChecked"]

export type StepRerun = {
  request: Pick<
    ObservebaseRequest,
    "id" | "allowed_actions" | "scope" | "from" | "to" | "requested_by"
  >
  onRerun: (next: ObservebaseRequest) => void
}

const shownTicks = 48

const tickClasses: Record<TickKind, string> = {
  done: "bg-status-ok",
  empty: "bg-muted-foreground/40",
  failed: "bg-status-critical",
  current: "bg-primary",
}

export function StepTicks({
  tally,
  withText = true,
}: {
  tally: StepTally
  withText?: boolean
}) {
  const ticks = tally.ticks.slice(-shownTicks)
  return (
    <div className="flex flex-wrap items-center gap-x-2.5 gap-y-1 text-13 text-muted-foreground">
      <span aria-hidden="true" className="flex flex-wrap gap-[3px]">
        {ticks.map((tick, index) => (
          <span
            key={index}
            className={cn("h-3.5 w-1.5 rounded-[2px]", tickClasses[tick])}
          />
        ))}
      </span>
      <span className={withText ? undefined : "sr-only"}>{tally.text}</span>
    </div>
  )
}

function useSecondClock(): number {
  const [now, setNow] = useState(Date.now)
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), 1000)
    return () => clearInterval(timer)
  }, [])
  return now
}

export function useElapsed(since: string | null): number | null {
  const now = useSecondClock()
  if (since === null) return null
  const start = Date.parse(since)
  return Number.isNaN(start) ? null : Math.max(0, now - start)
}

export function CurrentStep({
  text,
  since,
}: {
  text: string
  since: string | null
}) {
  const elapsed = useElapsed(since)
  return (
    <div className="flex items-center gap-2.5 rounded-control bg-muted px-3 py-2.5 text-13">
      <span
        aria-hidden="true"
        className="size-2 flex-none rounded-full bg-primary"
      />
      <span className="min-w-0 flex-1 truncate" title={text}>
        {text}
      </span>
      {elapsed === null ? null : (
        <span className="flex-none font-mono text-xs text-muted-foreground">
          {elapsed < 60_000
            ? durationText(Math.floor(elapsed / 100) * 100)
            : formatRunDuration(elapsed)}
        </span>
      )}
    </div>
  )
}

function ProblemIcon({ tone }: { tone: StepProblem["tone"] }) {
  const className = "size-3.5 flex-none"
  switch (tone) {
    case "unreachable":
      return (
        <PlugIcon
          aria-hidden="true"
          className={cn(className, "text-status-critical")}
        />
      )
    case "timeout":
      return (
        <ClockIcon
          aria-hidden="true"
          className={cn(className, "text-status-warning")}
        />
      )
    case "no-access":
      return (
        <LockIcon
          aria-hidden="true"
          className={cn(className, "text-status-critical")}
        />
      )
    case "empty":
      return (
        <CheckIcon
          aria-hidden="true"
          className={cn(className, "text-muted-foreground")}
        />
      )
    case "failed":
      return (
        <TriangleAlertIcon
          aria-hidden="true"
          className={cn(className, "text-status-critical")}
        />
      )
  }
}

function RowIcon({
  step,
  problem,
}: {
  step: AgentStep
  problem: StepProblem | null
}) {
  const className = "size-3.5 flex-none"
  if (problem?.tone === "timeout") {
    return (
      <TriangleAlertIcon
        aria-hidden="true"
        className={cn(className, "text-status-warning")}
      />
    )
  }
  if (step.status === "error") {
    return (
      <XIcon
        aria-hidden="true"
        className={cn(className, "text-status-critical")}
      />
    )
  }
  return (
    <CheckIcon
      aria-hidden="true"
      className={cn(
        className,
        problem?.tone === "empty" ? "text-muted-foreground" : "text-status-ok"
      )}
    />
  )
}

function actionWindow(action: StepAction, rerun: StepRerun) {
  switch (action.kind) {
    case "retry": {
      const window = sameWindow(rerun.request)
      return window === null ? null : { label: action.label, window }
    }
    case "narrow": {
      const window = narrowerWindow(rerun.request)
      return window === null
        ? null
        : { label: `Narrow to ${window.label}`, window }
    }
    case "widen": {
      const window = widerWindow(rerun.request)
      return window === null
        ? null
        : { label: `Widen to ${window.label}`, window }
    }
  }
}

export type StepAskAdmin = (step: AgentStep) => ReactNode

function ProblemLine({
  step,
  problem,
  rerun,
  askAdmin,
}: {
  step: AgentStep
  problem: StepProblem
  rerun: StepRerun | null
  askAdmin: StepAskAdmin | null
}) {
  const action =
    problem.action === null || rerun === null
      ? null
      : actionWindow(problem.action, rerun)
  return (
    <div className="flex min-h-7 flex-wrap items-center gap-2.5 pl-6 font-sans text-13">
      <ProblemIcon tone={problem.tone} />
      <span className="min-w-0 flex-1 wrap-anywhere">{problem.text}</span>
      {action === null || rerun === null ? null : (
        <StepRerunButton
          request={rerun.request}
          label={action.label}
          window={action.window}
          quiet={problem.tone === "empty"}
          onRerun={rerun.onRerun}
        />
      )}
      {problem.tone === "no-access" && askAdmin !== null
        ? askAdmin(step)
        : null}
    </div>
  )
}

function showEvidence(elementId: string) {
  const element = document.getElementById(elementId)
  if (element === null) return
  element.scrollIntoView({ block: "nearest" })
  element.focus({ preventScroll: true })
}

type RowContext = {
  requestId: string
  range: StepRange
  notChecked: readonly NotChecked[]
  evidenceTitles: ReadonlyMap<string, string>
  datasourceType: (uid: string) => string | undefined
  rerun: StepRerun | null
  askAdmin: StepAskAdmin | null
}

function StepRow({ step, context }: { step: AgentStep; context: RowContext }) {
  const rail = useRailRoute()
  const [open, setOpen] = useState(false)
  const queryId = useId()
  const query = step.query
  const type =
    query === undefined
      ? undefined
      : context.datasourceType(query.datasource_uid)
  const evidenceTitle =
    query?.evidence_id === undefined
      ? null
      : (context.evidenceTitles.get(query.evidence_id) ?? null)
  const title = stepTitle(step, type, evidenceTitle)
  const problem = stepProblem(step, context.notChecked)
  const explore =
    query === undefined
      ? null
      : stepExploreTarget(query, step.tool, type, context.range)
  const titleText =
    title.label === null ? title.action : `${title.action} · ${title.label}`
  return (
    <li className="flex flex-col gap-1.5">
      <div className="flex min-w-0 items-baseline gap-2.5 font-mono text-13">
        <span className="flex h-[1.45em] items-center">
          <RowIcon step={step} problem={problem} />
        </span>
        {query === undefined ? (
          <span className="min-w-0 flex-1 wrap-anywhere">{titleText}</span>
        ) : (
          <button
            type="button"
            aria-expanded={open}
            aria-controls={queryId}
            onClick={() => setOpen((value) => !value)}
            className="min-w-0 flex-1 rounded-sm text-left wrap-anywhere outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring"
          >
            {titleText}
          </button>
        )}
        {step.status === "error" ? (
          <span className="sr-only">failed</span>
        ) : null}
        {query === undefined ? null : (
          <span className="max-w-[30%] flex-none truncate text-xs text-muted-foreground">
            {query.datasource_name}
          </span>
        )}
        <span className="w-12 flex-none text-right text-xs text-muted-foreground">
          {durationText(step.duration_ms)}
        </span>
      </div>
      {query !== undefined && open ? (
        <div id={queryId} className="flex flex-col gap-1.5 pl-6">
          <code className="rounded-control bg-muted px-3 py-2 font-mono text-xs wrap-anywhere whitespace-pre-wrap">
            {query.text}
          </code>
          <div className="flex flex-wrap items-center gap-x-1 gap-y-1 text-xs text-muted-foreground">
            <CopyButton
              text={query.text}
              label="Copy query"
              variant="ghost"
              size="xs"
            >
              Copy
            </CopyButton>
            {explore === null ? null : (
              <Link
                {...explore}
                className={cn(buttonVariants({ variant: "ghost", size: "xs" }))}
              >
                <ExternalLinkIcon aria-hidden="true" />
                Open in Explore
              </Link>
            )}
            <span className="px-2">
              {queryResultText(query)}
              {query.evidence_id === undefined ? null : (
                <>
                  {" · "}
                  <button
                    type="button"
                    onClick={() => {
                      const evidenceId = query.evidence_id ?? ""
                      if (rail === null) {
                        showEvidence(
                          evidenceElementId(context.requestId, evidenceId)
                        )
                      } else {
                        rail.pick(context.requestId, evidenceId)
                      }
                    }}
                    className="rounded-sm text-foreground underline outline-none focus-visible:ring-2 focus-visible:ring-ring"
                  >
                    became {evidenceLabel(query.evidence_id)}
                  </button>
                </>
              )}
            </span>
          </div>
        </div>
      ) : null}
      {problem === null ||
      (problem.tone === "empty" && !open && context.rerun === null) ? null : (
        <ProblemLine
          step={step}
          problem={problem}
          rerun={context.rerun}
          askAdmin={context.askAdmin}
        />
      )}
    </li>
  )
}

export function StepRows({
  steps,
  requestId,
  range,
  notChecked = [],
  evidenceTitles = new Map<string, string>(),
  rerun = null,
  askAdmin = null,
  heading,
  latest,
}: {
  steps: readonly AgentStep[]
  requestId: string
  range: StepRange
  notChecked?: readonly NotChecked[] | undefined
  evidenceTitles?: ReadonlyMap<string, string>
  rerun?: StepRerun | null
  askAdmin?: StepAskAdmin | null
  heading?: string | undefined
  latest?: number | undefined
}) {
  const datasources = useDatasources().data
  const [all, setAll] = useState(false)
  const listId = useId()
  if (steps.length === 0) return null
  const clipped = latest !== undefined && !all && steps.length > latest
  const shown = clipped ? steps.slice(-latest) : steps
  const context: RowContext = {
    requestId,
    range,
    notChecked,
    evidenceTitles,
    datasourceType: (uid) => datasourceTypeOf(datasources, uid),
    rerun,
    askAdmin,
  }
  return (
    <div className="flex flex-col gap-2">
      {heading === undefined ? null : (
        <p className="text-13 text-muted-foreground">{heading}</p>
      )}
      <ol id={listId} aria-label="Steps" className="flex flex-col gap-2">
        {shown.map((step, index) => (
          <StepRow key={`${step.at}-${index}`} step={step} context={context} />
        ))}
      </ol>
      {latest !== undefined && steps.length > latest ? (
        <button
          type="button"
          aria-expanded={all}
          aria-controls={listId}
          onClick={() => setAll((value) => !value)}
          className="inline-flex items-center gap-1.5 self-start rounded-sm pl-0.5 text-13 outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring"
        >
          <ChevronDownIcon
            aria-hidden="true"
            className={cn("size-3.5", all && "rotate-180")}
          />
          {all ? `Last ${latest} steps` : `All ${steps.length} steps`}
        </button>
      ) : null}
    </div>
  )
}

export function problemSteps(
  steps: readonly AgentStep[],
  partial: boolean
): AgentStep[] {
  return steps.filter(
    (step) => step.status === "error" || (partial && step.query?.empty === true)
  )
}
