import type { ReactNode } from "react"
import { useQuery } from "@tanstack/react-query"
import { Link } from "@tanstack/react-router"
import { ExternalLinkIcon } from "lucide-react"

import { ApiError, loadProblemText } from "@/api/errors"
import { LoadProblem } from "@/components/load-problem"
import { PageHeader } from "@/components/page-header"
import { RelativeTime } from "@/components/relative-time"
import { StatusLabel } from "@/components/status-label"
import { buttonVariants } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { couldNotLoad } from "@/lib/copy"
import { cn } from "@/lib/utils"
import { safeUrl, webAddress } from "@/panels/text/safe-url"

import { AlertService } from "./alert-service"
import { alertStatus, type Alert } from "./alert-view"
import { alertQuery } from "./queries"

export function AlertPage({ id }: { id: string }) {
  const query = useQuery(alertQuery(id))
  if (query.data !== undefined) return <LoadedAlert alert={query.data} />
  if (
    query.error instanceof ApiError &&
    (query.error.status === 404 || query.error.status === 400)
  ) {
    return <AlertNotFound />
  }
  if (query.isError) {
    return (
      <LoadProblem
        title={couldNotLoad("this alert")}
        detail={loadProblemText(query.error)}
        retrying={query.isFetching}
        onRetry={() => void query.refetch()}
      />
    )
  }
  return <Skeleton aria-busy="true" className="h-40 rounded-card" />
}

function AlertNotFound() {
  return (
    <div className="flex min-h-full flex-col items-center justify-center gap-4 text-center">
      <h1 className="text-2xl font-semibold">Alert not found</h1>
      <p className="text-sm text-muted-foreground">
        This alert does not exist or was deleted. Alerts are kept for 90 days
        after they were last received.
      </p>
      <Link to="/alerts" className={cn(buttonVariants({ variant: "outline" }))}>
        Back to Alerts
      </Link>
    </div>
  )
}

function LoadedAlert({ alert }: { alert: Alert }) {
  const status = alertStatus(alert)
  const url = alert.url === null ? "" : safeUrl(alert.url)
  return (
    <div className="flex w-full min-w-0 flex-col gap-6">
      <PageHeader
        title={alert.title}
        actions={
          url === "" ? undefined : (
            <a
              href={url}
              target="_blank"
              rel="noreferrer"
              className={cn(buttonVariants({ variant: "outline" }))}
            >
              <ExternalLinkIcon aria-hidden="true" />
              Open in the alerting tool
              <span className="sr-only"> (opens in a new tab)</span>
            </a>
          )
        }
      />
      {alert.summary === "" || alert.summary === alert.title ? null : (
        <p className="max-w-[80ch] text-sm wrap-anywhere whitespace-pre-wrap">
          {alert.summary}
        </p>
      )}
      <dl className="grid grid-cols-2 gap-x-6 gap-y-4 min-[900px]:grid-cols-4">
        <Fact label="State">
          <StatusLabel tone={status.tone}>{status.label}</StatusLabel>
        </Fact>
        <Fact label="Severity">{alert.severity ?? "Not set"}</Fact>
        <Fact label="Service">
          {alert.service === null ? (
            "Not set"
          ) : (
            <AlertService name={alert.service} />
          )}
        </Fact>
        <Fact label="Sent by">{alert.source.name}</Fact>
        <Fact label="Fired">
          <RelativeTime iso={alert.started_at} />
        </Fact>
        <Fact label="Resolved">
          <RelativeTime iso={alert.ended_at} fallback="Not yet" />
        </Fact>
        <Fact label="Last received">
          <RelativeTime iso={alert.received_at} />
        </Fact>
        <Fact label="Times fired">{alert.count}</Fact>
        {url === "" ? null : (
          <Fact label="Alerting tool">
            {new URL(url, location.origin).host}
          </Fact>
        )}
      </dl>
      <Pairs title="Labels" pairs={alert.labels} />
      <Pairs title="Annotations" pairs={alert.annotations} />
    </div>
  )
}

function Fact({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex min-w-0 flex-col gap-0.5">
      <dt className="text-xs text-muted-foreground">{label}</dt>
      <dd className="text-13 wrap-anywhere">{children}</dd>
    </div>
  )
}

function Pairs({
  title,
  pairs,
}: {
  title: string
  pairs: Record<string, string>
}) {
  const entries = Object.entries(pairs).sort(([a], [b]) => a.localeCompare(b))
  if (entries.length === 0) return null
  return (
    <section aria-label={title} className="flex flex-col gap-2">
      <h2 className="text-sm font-semibold">{title}</h2>
      <dl className="divide-y rounded-card border bg-background text-13">
        {entries.map(([name, value]) => (
          <div
            key={name}
            className="grid gap-x-4 gap-y-0.5 px-4 py-2 min-[900px]:grid-cols-[220px_1fr]"
          >
            <dt className="wrap-anywhere text-muted-foreground">{name}</dt>
            <dd className="min-w-0 wrap-anywhere whitespace-pre-wrap">
              <PairValue value={value} />
            </dd>
          </div>
        ))}
      </dl>
    </section>
  )
}

function PairValue({ value }: { value: string }) {
  const address = webAddress(value)
  if (address === null) return value
  return (
    <a
      href={address}
      target="_blank"
      rel="noreferrer"
      className="underline underline-offset-4"
    >
      {value}
      <span className="sr-only"> (opens in a new tab)</span>
    </a>
  )
}
