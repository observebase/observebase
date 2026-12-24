import {
  CheckIcon,
  ClockIcon,
  LayoutDashboardIcon,
  PanelsTopLeftIcon,
  SearchIcon,
  TargetIcon,
  TriangleAlertIcon,
  XIcon,
  type LucideIcon,
} from "lucide-react"

import { useId, useState } from "react"
import { useQuery } from "@tanstack/react-query"

import type { components } from "@/api/schema.gen"
import { AuthorMark } from "@/components/author-mark"
import { CopyButton } from "@/components/copy-button"
import { Badge, type BadgeVariant } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { isLongPrompt } from "@/chat/prompt-length"
import { tookText } from "@/chat/turn-model"
import { privateChatText } from "@/observebase/run-words"
import { markOfAuthor } from "@/lib/author"
import { cn } from "@/lib/utils"
import { costText } from "@/observebase/conversation"
import { proposalQuery } from "@/proposals/queries"

import {
  budgetOf,
  budgetStepText,
  lastBudgetStep,
  leadingHypothesis,
  ledgerCountsText,
  runKindOf,
  runMetaText,
  runStateOf,
  stageMarks,
  stages,
  windowText,
  type RunKind,
  type RunStateView,
} from "./run-record"
import { waitingStatus } from "./proposal-model"
import { useRailStore } from "./rail-store"

type AgentStep = components["schemas"]["AgentStep"]
type AgentUsage = components["schemas"]["AgentUsage"]
type AgentRequest = components["schemas"]["AgentRequest"]

type HeaderRun = Parameters<typeof runKindOf>[0] &
  Parameters<typeof runStateOf>[0] &
  Pick<AgentRequest, "started_at" | "finished_at">

const kindIcons: Record<RunKind, LucideIcon> = {
  Ask: SearchIcon,
  Investigate: TargetIcon,
  Revise: PanelsTopLeftIcon,
  Build: LayoutDashboardIcon,
}

export function RunKindChip({ kind }: { kind: RunKind }) {
  const Icon = kindIcons[kind]
  return (
    <Badge>
      <Icon aria-hidden="true" />
      {kind}
    </Badge>
  )
}

const stateVariants: Record<RunStateView["tone"], BadgeVariant> = {
  running: "accent",
  ok: "ok",
  warning: "warning",
  critical: "critical",
  none: "muted",
}

const stateIcons: Partial<Record<RunStateView["tone"], LucideIcon>> = {
  ok: CheckIcon,
  warning: TriangleAlertIcon,
  critical: XIcon,
}

export function RunStateChip({
  state,
  proposalId,
}: {
  state: RunStateView
  proposalId?: string | null | undefined
}) {
  const proposal = useQuery({
    ...proposalQuery(proposalId ?? ""),
    enabled: proposalId != null,
  }).data
  const waiting = proposal === undefined ? null : waitingStatus(proposal)
  const shown: RunStateView =
    waiting === null ? state : { word: waiting, tone: "none" }
  const Icon = waiting === null ? stateIcons[shown.tone] : ClockIcon
  return (
    <Badge data-status={shown.tone} variant={stateVariants[shown.tone]}>
      {Icon === undefined ? null : <Icon aria-hidden="true" />}
      {shown.word}
    </Badge>
  )
}

export function shownState(kind: RunKind, state: RunStateView): boolean {
  return !(kind === "Ask" && state.word === "Answered")
}

export function RunHeaderLine({
  run,
  detail,
}: {
  run: HeaderRun
  detail: AgentRequest | undefined
}) {
  const kind = runKindOf(run)
  const state = runStateOf(detail ?? run, kind, detail?.finding ?? null)
  const active = run.status === "queued" || run.status === "running"
  const meta =
    detail === undefined
      ? null
      : runMetaText({
          steps: detail.steps.length,
          running: active,
          took: tookText(run.started_at, run.finished_at),
          cost: costText(detail.usage?.cost_usd),
          window: kind === "Revise" ? null : windowText(detail),
        })
  return (
    <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-13">
      <RunKindChip kind={kind} />
      {shownState(kind, state) ? (
        <RunStateChip state={state} proposalId={detail?.proposal_id} />
      ) : null}
      {meta === null ? null : (
        <span className="ml-auto font-mono text-xs text-muted-foreground">
          {meta}
        </span>
      )}
    </div>
  )
}

export function RunTitle({ prompt }: { prompt: string | null }) {
  const bodyId = useId()
  const [expanded, setExpanded] = useState(false)
  if (prompt === null) {
    return (
      <div className="text-sm text-muted-foreground">{privateChatText}</div>
    )
  }
  const long = isLongPrompt(prompt)
  return (
    <div className="group/title flex flex-col items-start gap-1">
      <div className="flex w-full items-start gap-1">
        <p
          id={bodyId}
          className={cn(
            "min-w-0 flex-1 text-base font-semibold wrap-anywhere",
            long && !expanded
              ? "line-clamp-4 whitespace-normal"
              : "whitespace-pre-wrap"
          )}
        >
          {prompt}
        </p>
        <CopyButton
          text={prompt}
          label="Copy message"
          size="icon-xs"
          className="opacity-0 group-focus-within/title:opacity-100 group-hover/title:opacity-100 [@media(hover:none)]:hidden"
        />
      </div>
      {long ? (
        <button
          type="button"
          aria-expanded={expanded}
          aria-controls={bodyId}
          className="rounded-sm text-xs text-muted-foreground underline outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
          onClick={() => setExpanded(!expanded)}
        >
          {expanded ? "Show less" : "Show the whole message"}
        </button>
      ) : null}
    </div>
  )
}

export function RunByline({
  requester,
  meta,
  avatar,
}: {
  requester: { id: string; name: string }
  meta: string | null
  avatar: boolean
}) {
  return (
    <p className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-0.5 text-xs text-muted-foreground">
      {avatar ? (
        <span className="inline-flex items-center gap-1.5">
          <AuthorMark
            mark={markOfAuthor({ kind: "user", ...requester })}
            size={20}
          />
          <span>{requester.name}</span>
        </span>
      ) : null}
      {meta === null || meta === "" ? null : (
        <span className="min-w-0 font-mono text-xs wrap-anywhere">{meta}</span>
      )}
    </p>
  )
}

export function StageTrack({
  stage,
  finished,
}: {
  stage: AgentUsage["stage"]
  finished: boolean
}) {
  const marks = stageMarks(stage, finished)
  return (
    <ol
      aria-label="Investigation stages"
      className="flex flex-wrap items-center gap-x-2 gap-y-1 text-13"
    >
      {stages.map((item, index) => {
        const mark = marks[index] ?? "todo"
        return (
          <li
            key={item.id}
            aria-current={mark === "current" ? "step" : undefined}
            className="flex items-center gap-2"
          >
            {index > 0 ? (
              <span aria-hidden="true" className="h-px w-5 bg-border" />
            ) : null}
            <span
              className={cn(
                "inline-flex items-center gap-1.5",
                mark === "todo" && "text-muted-foreground",
                mark === "current" && "font-medium text-on-primary-container"
              )}
            >
              {mark === "done" ? (
                <CheckIcon
                  aria-hidden="true"
                  className={cn(
                    "size-3.5",
                    finished ? "text-status-ok" : "text-muted-foreground"
                  )}
                />
              ) : (
                <span
                  aria-hidden="true"
                  className={cn(
                    "size-1.5 rounded-full",
                    mark === "current" ? "bg-primary" : "bg-border"
                  )}
                />
              )}
              {item.label}
              {mark === "done" ? <span className="sr-only">, done</span> : null}
              {mark === "current" ? (
                <span className="sr-only">, current</span>
              ) : null}
            </span>
          </li>
        )
      })}
    </ol>
  )
}

export function BudgetTrack({
  usage,
  steps,
  growth: withGrowth,
}: {
  usage: AgentUsage | null
  steps: readonly AgentStep[]
  growth: boolean
}) {
  const budget = budgetOf(usage)
  if (budget === null) return null
  const scale = Math.max(budget.ceiling ?? budget.limit, budget.limit, 1)
  const growth = withGrowth ? lastBudgetStep(steps) : null
  const used = Math.min(budget.used, budget.limit)
  return (
    <div className="flex flex-col gap-2 text-13">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
        <span className="text-muted-foreground">Budget</span>
        <span
          role="meter"
          aria-label="Model calls used"
          aria-valuemin={0}
          aria-valuemax={budget.limit}
          aria-valuenow={used}
          aria-valuetext={budget.text}
          className="relative h-1.5 w-32 flex-none rounded-full bg-muted sm:w-52"
        >
          <span
            className="absolute inset-y-0 left-0 rounded-full bg-primary"
            style={{ width: `${(used / scale) * 100}%` }}
          />
          {budget.ceiling === null ? null : (
            <span
              aria-hidden="true"
              className="absolute -inset-y-0.5 w-px bg-foreground/60"
              style={{ left: `${(budget.limit / scale) * 100}%` }}
            />
          )}
          <span
            aria-hidden="true"
            className="absolute -inset-y-1 -right-1 w-0.5 bg-foreground"
          />
        </span>
        <span className="font-mono text-xs">{budget.calls}</span>
        {budget.ceiling === null ? null : (
          <span className="text-xs text-muted-foreground">
            ceiling {budget.ceiling}
          </span>
        )}
      </div>
      {growth === null ? null : (
        <p className="text-muted-foreground">{budgetStepText(growth)}</p>
      )}
    </div>
  )
}

export function LeadingHypothesisBlock({
  runId,
  usage,
}: {
  runId: string
  usage: AgentUsage | null
}) {
  const lead = leadingHypothesis(usage)
  if (lead === null) return null
  const counts = ledgerCountsText(usage, false)
  return (
    <div className="flex flex-col gap-1.5">
      <p className="text-13 text-muted-foreground">Leading hypothesis</p>
      <p className="flex items-baseline gap-2 text-[15px]">
        <span className="font-mono text-xs text-muted-foreground">
          {lead.label}
        </span>
        <span className="min-w-0 wrap-anywhere">{lead.text}</span>
      </p>
      <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-13 text-muted-foreground">
        {counts.map((count) => (
          <span key={count}>{count}</span>
        ))}
        <Button
          type="button"
          variant="ghost"
          size="sm"
          className="ml-auto"
          onClick={() => useRailStore.getState().openTab("ledger", runId)}
        >
          Open the ledger
        </Button>
      </div>
    </div>
  )
}

export function RailButtons({
  runId,
  ledger,
  evidence,
}: {
  runId: string
  ledger: number | null
  evidence: number
}) {
  return (
    <div className={cn("grid gap-2", ledger === null ? "" : "grid-cols-2")}>
      {ledger === null ? null : (
        <Button
          type="button"
          variant="outline"
          className="h-11"
          onClick={() => useRailStore.getState().openTab("ledger", runId)}
        >
          Ledger {ledger}
        </Button>
      )}
      <Button
        type="button"
        variant="outline"
        className="h-11"
        onClick={() => useRailStore.getState().openTab("evidence", runId)}
      >
        Evidence {evidence}
      </Button>
    </div>
  )
}
