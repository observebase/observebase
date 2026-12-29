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
import { useQuery } from "@tanstack/react-query"

import type { components } from "@/api/schema.gen"
import { Badge, type BadgeVariant } from "@/components/ui/badge"
import { tookText } from "@/chat/turn-model"
import { cn } from "@/lib/utils"
import { costText } from "@/observebase/conversation"
import { proposalQuery } from "@/proposals/queries"

import {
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

function RunKindChip({ kind }: { kind: RunKind }) {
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

function RunStateChip({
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

function shownState(kind: RunKind, state: RunStateView): boolean {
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
