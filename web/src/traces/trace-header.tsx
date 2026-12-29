import { useMemo, type ReactNode } from "react"
import { Link, useRouter } from "@tanstack/react-router"
import { ArrowLeftIcon } from "lucide-react"

import { useNarrow } from "@/lib/use-narrow"
import { CopyButton } from "@/components/copy-button"
import { buttonVariants } from "@/components/ui/button"
import type { DatasourceStatus } from "@/datasources/queries"
import { useDocumentTitle } from "@/lib/document-title"
import { tracesLink } from "@/lib/links"
import { zonedDateTimeMs } from "@/lib/time"
import { cn } from "@/lib/utils"
import { appPath } from "@/lib/workspace-base"
import { criticalPath } from "@/panels/traces/span-filters"
import type { TraceViewProps } from "@/panels/traces/traces-panel"
import { TopRowActions } from "@/shell/top-row-actions"
import { TopRowTitle, topRowTitleClass } from "@/shell/top-row-title"
import { currentTraceOrigin } from "@/traces/trace-origin"

import { slowestOnPath } from "./trace-services"

export type TraceModelData = TraceViewProps["model"]

export type PageActions = {
  time: ReactNode
  share: ReactNode
  link: string | null
}
type TraceActions = {
  logs: ReactNode
  keep: ReactNode
  more: ReactNode
}

export function TraceHeader({
  id,
  datasource,
  model,
  traceActions,
  actions,
}: {
  id: string
  datasource?: DatasourceStatus | undefined
  model?: TraceModelData | undefined
  traceActions?: TraceActions | undefined
  actions: PageActions
}) {
  const phone = useNarrow()
  const title = model
    ? [model.rootService, model.rootOperation].filter(Boolean).join(" ")
    : ""
  useDocumentTitle(
    title
      ? `${title} - Trace - Observebase`
      : `Trace ${id.slice(0, 8)} - Observebase`
  )
  return (
    <>
      <TopRowTitle>
        {datasource ? (
          <>
            <Link
              {...tracesLink(datasource.uid)}
              title={datasource.name}
              className="max-w-[40%] shrink-0 truncate rounded-control text-muted-foreground no-underline outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
            >
              {datasource.name}
            </Link>
            <span aria-hidden="true" className="text-muted-foreground">
              /
            </span>
          </>
        ) : null}
        <span aria-current="page" className={cn(topRowTitleClass, "min-w-16")}>
          {title || "Trace"}
        </span>
      </TopRowTitle>
      <TopRowActions>
        {actions.time}
        {phone ? null : traceActions?.logs}
        {phone ? null : traceActions?.keep}
        {traceActions === undefined ? actions.share : traceActions.more}
      </TopRowActions>
      <BackToOrigin />
      {phone ? (
        <div className="flex flex-wrap gap-2">
          {traceActions?.logs}
          {traceActions?.keep}
        </div>
      ) : null}
      <h1 className="sr-only text-xl font-semibold tracking-[-0.01em] narrow:not-sr-only">
        {title || "Trace"}
      </h1>
      <div className="flex flex-wrap items-center gap-x-5 gap-y-1 text-13">
        {model ? <ModelStats model={model} /> : null}
        <Stat label="Trace">
          <span className="font-mono text-xs">{id.slice(0, 8)}</span>
          <CopyButton size="icon-xs" text={id} label="Copy trace id" />
        </Stat>
      </div>
    </>
  )
}

function BackToOrigin() {
  const router = useRouter()
  const origin = currentTraceOrigin()
  if (origin === null) return null
  return (
    <a
      href={appPath(origin.href)}
      onClick={(event) => {
        if (event.button !== 0 || event.metaKey || event.ctrlKey) return
        event.preventDefault()
        void router.navigate({ href: origin.href })
      }}
      className={cn(
        buttonVariants({ variant: "ghost", size: "sm" }),
        "w-fit self-start no-underline"
      )}
    >
      <ArrowLeftIcon aria-hidden="true" data-icon="inline-start" />
      {origin.label}
    </a>
  )
}

function Stat({ label, children }: { label: string; children: ReactNode }) {
  return (
    <span className="inline-flex items-center gap-1.5">
      <span className="text-muted-foreground">{label}</span>
      {children}
    </span>
  )
}

function ModelStats({ model }: { model: TraceModelData }) {
  const errors = model.spans.filter((span) => span.error).length
  const services = new Set(model.spans.map((span) => span.service)).size
  const slowest = useMemo(
    () => slowestOnPath(model.spans, criticalPath(model.spans)),
    [model.spans]
  )
  return (
    <>
      <Stat label="Duration">
        <span className="tabular-nums">
          {model.formatDuration(model.duration)}
        </span>
      </Stat>
      <Stat label="Spans">
        <span className="tabular-nums">
          {model.spans.length.toLocaleString("en")}
        </span>
      </Stat>
      <Stat label="Services">
        <span className="tabular-nums">{services}</span>
      </Stat>
      <Stat label="Errors">
        <span
          className={cn("tabular-nums", errors > 0 && "text-status-critical")}
        >
          {errors.toLocaleString("en")}
        </span>
      </Stat>
      <Stat label="Started">
        <time
          dateTime={new Date(model.start).toISOString()}
          className="tabular-nums"
        >
          {zonedDateTimeMs(model.start, undefined)}
        </time>
      </Stat>
      {slowest && slowest.service ? (
        <Stat label="Slowest service">
          <span>
            {slowest.service},{" "}
            <span className="tabular-nums">
              {model.formatDuration(slowest.ms)}
            </span>{" "}
            on the critical path
          </span>
        </Stat>
      ) : null}
    </>
  )
}
