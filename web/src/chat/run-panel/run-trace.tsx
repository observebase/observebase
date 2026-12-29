import { Link } from "@tanstack/react-router"
import {
  ActivityIcon,
  ChartLineIcon,
  ChevronDownIcon,
  ChevronRightIcon,
  ExternalLinkIcon,
  FileIcon,
  NetworkIcon,
  SearchIcon,
  SparkleIcon,
  XIcon,
  type LucideIcon,
} from "lucide-react"
import { Fragment, useEffect, useId, useState, type ReactNode } from "react"

import { FigureText } from "@/answers/figure-text"
import { stepExploreKind, stepExploreTarget } from "@/runs/step-explore"
import { Button, buttonVariants } from "@/components/ui/button"
import { CopyButton } from "@/components/copy-button"
import { StatusIcon, StatusLabel } from "@/components/status-label"
import { datasourceTypeOf, useDatasources } from "@/datasources/queries"
import type { ExploreKind, exploreLink } from "@/datasources/sources"
import { cn } from "@/lib/utils"
import {
  useModelCatalogue,
  type ObservebaseRequest,
} from "@/observebase/queries"
import type { Step } from "@/observebase/request-model"
import { useRunEvents } from "@/observebase/use-run-events"

import { isWorking } from "../chat-messages"
import { useSecondClock } from "../run-duration"
import {
  runStateWord,
  codeGroupLabel,
  codeGroupMetaText,
  evidenceNumber,
  runRange,
  runSummary,
  stepBar,
  stepCallBlocks,
  stepCallCutText,
  stepDurationText,
  stepElementId,
  stepIconKind,
  stepMetaText,
  stepResultText,
  traceRows,
  type CodeGroup,
  type StepBar,
  type StepIconKind,
} from "./run-trace-model"

type ExploreTarget = ReturnType<typeof exploreLink>

function Summary({ request }: { request: ObservebaseRequest }) {
  const models = useModelCatalogue().data?.models ?? []
  const { state, parts } = runSummary(request, models)
  return (
    <p
      aria-label="Run summary"
      className="flex flex-wrap items-center gap-x-3.5 gap-y-1 border-b pb-2.5 text-xs text-muted-foreground"
    >
      <StatusLabel tone={state.tone}>
        <span className="font-medium text-foreground">{state.word}</span>
      </StatusLabel>
      {parts.map((part, index) => (
        <span key={index}>{part}</span>
      ))}
    </p>
  )
}

const stepIcons: Record<StepIconKind, LucideIcon> = {
  failed: XIcon,
  reasoning: SparkleIcon,
  answer: FileIcon,
  metrics: ChartLineIcon,
  logs: ActivityIcon,
  traces: NetworkIcon,
  read: SearchIcon,
}

const exploreLabels: Record<ExploreKind, string> = {
  metrics: "Open in Metrics",
  logs: "Open in Logs",
  traces: "Open in Traces",
}

type RowShape = {
  expanded: boolean
  icon: StepIconKind
  title: string
  meta: string
  bar: StepBar | null
  duration: string
  controls: string
  onToggle: () => void
}

function Row({
  expanded,
  icon,
  title,
  meta,
  bar,
  duration,
  controls,
  onToggle,
}: RowShape) {
  const Chevron = expanded ? ChevronDownIcon : ChevronRightIcon
  const Icon = stepIcons[icon]
  return (
    <button
      type="button"
      aria-expanded={expanded}
      aria-controls={controls}
      onClick={onToggle}
      className="relative flex min-h-10 w-full cursor-pointer items-center gap-2 rounded-card px-2 py-1 text-left outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring aria-expanded:bg-muted"
    >
      <Chevron
        aria-hidden="true"
        className="size-4 flex-none text-muted-foreground"
      />
      <Icon
        aria-hidden="true"
        className="size-4 flex-none text-muted-foreground"
      />
      {icon === "failed" ? <span className="sr-only">Failed</span> : null}
      <span className="min-w-0 flex-1">
        <span className="block truncate text-13">
          <FigureText text={title} />
        </span>
        <span className="block truncate text-xs text-muted-foreground">
          {meta}
        </span>
      </span>
      {bar === null ? null : (
        <span
          aria-hidden="true"
          className="relative h-1.5 w-[72px] flex-none rounded-full bg-muted"
        >
          <span
            className="absolute inset-y-0 rounded-full bg-series-1"
            style={{ left: `${bar.left}%`, width: `${bar.width}%` }}
          />
        </span>
      )}
      <span className="w-11 flex-none text-right text-xs text-muted-foreground tabular-nums">
        {duration}
      </span>
    </button>
  )
}

function Field({ label, children }: { label: string; children: ReactNode }) {
  return (
    <>
      <dt className="text-muted-foreground">{label}</dt>
      <dd className="min-w-0 wrap-anywhere">{children}</dd>
    </>
  )
}

function Detail({
  step,
  id,
  cited,
  explore,
  onCite,
}: {
  step: Step
  id: string
  cited: boolean
  explore: { kind: ExploreKind; link: ExploreTarget } | null
  onCite: (evidenceId: string) => void
}) {
  const query = step.query
  const source = step.source ?? query?.datasource_name
  const result = stepResultText(step)
  const evidenceId = query?.evidence_id
  const citedId = cited ? evidenceId : undefined
  return (
    <div
      id={id}
      className="flex flex-col gap-2 pt-1.5 pr-2 pb-2.5 pl-[52px] text-xs"
    >
      <dl className="grid grid-cols-[4rem_minmax(0,1fr)] gap-x-3 leading-[1.7]">
        <Field label="Tool">
          <code className="font-mono text-xs">{step.tool}</code>
        </Field>
        {source === undefined || source === "" ? null : (
          <Field label="Source">{source}</Field>
        )}
        {query === undefined ? null : (
          <Field label="Query">
            <code className="font-mono text-xs break-all whitespace-pre-wrap">
              {query.text}
            </code>
          </Field>
        )}
        {result === null ? null : <Field label="Returned">{result}</Field>}
        {stepCallBlocks(step).map((block) => (
          <Fragment key={block.label}>
            <dt className="text-muted-foreground">{block.label}</dt>
            <dd className="flex min-w-0 flex-col gap-1">
              <span className="flex min-w-0 items-start gap-1.5">
                <pre
                  aria-label={block.label}
                  className="max-h-64 min-w-0 flex-1 overflow-auto rounded-control bg-muted px-2 py-1.5 font-mono text-xs break-all whitespace-pre-wrap"
                >
                  {block.text}
                </pre>
                <CopyButton
                  size="icon-xs"
                  text={block.text}
                  label={`Copy ${block.label.toLowerCase()}`}
                />
              </span>
              {block.cut ? (
                <span className="text-xs text-muted-foreground">
                  {stepCallCutText}
                </span>
              ) : null}
            </dd>
          </Fragment>
        ))}
      </dl>
      {query === undefined && citedId === undefined ? null : (
        <div className="mt-1 flex items-center gap-1.5">
          {explore === null ? null : (
            <Link
              {...explore.link}
              className={cn(
                buttonVariants({ variant: "outline", size: "sm" }),
                "h-[26px]"
              )}
            >
              <ExternalLinkIcon aria-hidden="true" />
              {exploreLabels[explore.kind]}
            </Link>
          )}
          {query === undefined ? null : (
            <CopyButton
              variant="ghost"
              size="sm"
              className="h-[26px]"
              text={query.text}
              label="Copy query"
            >
              Copy query
            </CopyButton>
          )}
          {citedId === undefined ? null : (
            <Button
              type="button"
              variant="ghost"
              size="xs"
              className="ml-auto font-normal text-muted-foreground"
              onClick={() => onCite(citedId)}
            >
              Cited as evidence {evidenceNumber(citedId)}
            </Button>
          )}
        </div>
      )}
    </div>
  )
}

function StepRow({
  requestId,
  run,
  step,
  index,
  now,
  datasourceType,
  expanded,
  cited,
  onToggle,
  onCite,
}: {
  requestId: string
  run: ObservebaseRequest
  step: Step
  index: number
  now: number
  datasourceType: (uid: string) => string | undefined
  expanded: boolean
  cited: boolean
  onToggle: () => void
  onCite: (evidenceId: string) => void
}) {
  const detailId = useId()
  const query = step.query
  const type =
    query === undefined ? undefined : datasourceType(query.datasource_uid)
  const kind = type === undefined ? null : stepExploreKind(type)
  const link =
    query === undefined
      ? null
      : stepExploreTarget(query, step.tool, type, runRange(run))
  return (
    <li id={stepElementId(requestId, index)}>
      <Row
        expanded={expanded}
        icon={stepIconKind(step, kind)}
        title={step.message}
        meta={stepMetaText(step)}
        bar={stepBar(step, run, now)}
        duration={stepDurationText(step.duration_ms)}
        controls={detailId}
        onToggle={onToggle}
      />
      {expanded ? (
        <Detail
          step={step}
          id={detailId}
          cited={cited}
          explore={kind === null || link === null ? null : { kind, link }}
          onCite={onCite}
        />
      ) : null}
    </li>
  )
}

function CodeGroupRow({
  group,
  expanded,
  onToggle,
  children,
}: {
  group: CodeGroup
  expanded: boolean
  onToggle: () => void
  children: ReactNode
}) {
  const listId = useId()
  return (
    <li>
      <Row
        expanded={expanded}
        icon={group.failed ? "failed" : "read"}
        title={codeGroupLabel}
        meta={codeGroupMetaText(group)}
        bar={null}
        duration={stepDurationText(group.durationMs)}
        controls={listId}
        onToggle={onToggle}
      />
      {expanded ? (
        <ol
          id={listId}
          aria-label="Reads this code made"
          className="m-0 flex list-none flex-col p-0 pt-1.5 pb-2.5 pl-11"
        >
          {children}
        </ol>
      ) : null}
    </li>
  )
}

export function RunTrace({
  request,
  open,
  citedIds,
  reveal,
  onToggle,
  onCite,
  onRevealed,
}: {
  request: ObservebaseRequest
  open: ReadonlySet<number>
  citedIds: ReadonlySet<string>
  reveal: number | null
  onToggle: (index: number) => void
  onCite: (evidenceId: string) => void
  onRevealed: () => void
}) {
  const [openGroups, setOpenGroups] = useState<ReadonlySet<string>>(
    () => new Set()
  )
  useRunEvents(request)
  const rows = traceRows(request.steps)
  const datasources = useDatasources().data
  const now = useSecondClock(request.finished_at === null)

  useEffect(() => {
    if (reveal === null) return
    document
      .getElementById(stepElementId(request.id, reveal))
      ?.scrollIntoView({ block: "nearest" })
    onRevealed()
  }, [reveal, request.id, onRevealed])

  function groupExpanded(group: CodeGroup): boolean {
    return (
      openGroups.has(group.key) ||
      group.steps.some(({ index }) => open.has(index))
    )
  }

  function toggleGroup(group: CodeGroup) {
    const closing = groupExpanded(group)
    setOpenGroups((current) => {
      const next = new Set(current)
      if (closing) next.delete(group.key)
      else next.add(group.key)
      return next
    })
    if (!closing) return
    for (const { index } of group.steps) {
      if (open.has(index)) onToggle(index)
    }
  }

  function stepRow(step: Step, index: number) {
    return (
      <StepRow
        key={`${step.at}-${index}`}
        requestId={request.id}
        run={request}
        step={step}
        index={index}
        now={now}
        datasourceType={(uid) => datasourceTypeOf(datasources, uid)}
        expanded={open.has(index)}
        cited={
          step.query?.evidence_id !== undefined &&
          citedIds.has(step.query.evidence_id)
        }
        onToggle={() => onToggle(index)}
        onCite={onCite}
      />
    )
  }

  const state = runStateWord(request)
  return (
    <div className="flex flex-col gap-3">
      <Summary request={request} />
      <ol
        aria-label="Steps"
        className="m-0 flex list-none flex-col gap-0.5 p-0"
      >
        {rows.map((row) =>
          row.kind === "step" ? (
            stepRow(row.step, row.index)
          ) : (
            <CodeGroupRow
              key={row.key}
              group={row}
              expanded={groupExpanded(row)}
              onToggle={() => toggleGroup(row)}
            >
              {row.steps.map(({ step, index }) => stepRow(step, index))}
            </CodeGroupRow>
          )
        )}
        {isWorking(request.state) ? (
          <li role="status" className="flex flex-col gap-0.5 px-2 py-2">
            <span className="flex items-center gap-2 text-13">
              <StatusIcon tone={state.tone} />
              {state.word}
            </span>
            {request.live_text === null || request.live_text === "" ? null : (
              <span className="pl-6 text-xs wrap-anywhere whitespace-pre-wrap text-muted-foreground">
                {request.live_text}
              </span>
            )}
          </li>
        ) : null}
      </ol>
    </div>
  )
}
