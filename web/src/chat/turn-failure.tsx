import { Link, useMatch, useNavigate } from "@tanstack/react-router"
import { useId, useState } from "react"
import { toast } from "sonner"

import { sentence } from "@/api/errors"
import { useOnDashboard } from "@/dashboards/use-on-dashboard"
import { Button, buttonVariants } from "@/components/ui/button"
import { roleAtLeast } from "@/lib/roles"
import { cn } from "@/lib/utils"
import {
  describeSubmitError,
  useRetryRequest,
  type ObservebaseRequest,
} from "@/observebase/queries"
import { dashboardLink, runLink } from "@/lib/links"
import {
  ConcludeStoppedButton,
  ContinueButton,
  ResumeButton,
} from "@/observebase/request-actions"
import {
  requestOrigin,
  type OriginFields,
  type RequestOrigin,
} from "@/observebase/request-origin"

import {
  failureAdminLink,
  failureSentence,
  failureText,
  type Ceiling,
} from "./failure-text"

export function RetryButton({
  busy,
  onClick,
  children,
}: {
  busy: boolean
  onClick: () => void
  children: string
}) {
  return (
    <Button
      variant="outline"
      size="sm"
      className="text-foreground"
      disabled={busy}
      aria-busy={busy}
      onClick={onClick}
    >
      {children}
    </Button>
  )
}

export function OpenDashboardLink({
  dashboardId,
  title,
  variant,
}: {
  dashboardId: string
  title?: string | undefined
  variant: "primary" | "outline"
}) {
  const onDashboard = useOnDashboard(dashboardId)
  if (onDashboard) return null
  return (
    <Link
      {...dashboardLink(dashboardId, title)}
      className={cn(
        buttonVariants(
          variant === "primary" ? {} : { variant: "outline", size: "sm" }
        )
      )}
    >
      Open dashboard
    </Link>
  )
}

type FailedRequest = OriginFields &
  Pick<
    ObservebaseRequest,
    | "id"
    | "dashboard_id"
    | "error"
    | "failure_code"
    | "continues_id"
    | "continued_by"
    | "retried_by"
    | "build"
    | "build_saved_at"
    | "allowed_actions"
  > &
  Partial<
    Pick<
      ObservebaseRequest,
      "steps" | "usage" | "daily_spend_limit_usd" | "model" | "canceled_by"
    >
  >

export type RunOpens = "chat" | "build" | "here"

function newRunPage(
  request: OriginFields & Pick<ObservebaseRequest, "dashboard_id">,
  opens: RunOpens
): "chat" | "build" | null {
  if (opens === "here") return null
  const origin = requestOrigin(request)
  if (origin === "observebase") return opens
  if (origin === "investigate" && request.dashboard_id === null) return "chat"
  return null
}

export function useOpenNewRun(
  request: OriginFields & Pick<ObservebaseRequest, "dashboard_id">,
  onRevised: (request: ObservebaseRequest) => void,
  opens: RunOpens = "chat"
): (next: ObservebaseRequest) => Promise<void> {
  const navigate = useNavigate()
  const page = newRunPage(request, opens)
  return async (next) => {
    if (page !== null) {
      await navigate({
        ...(page === "build"
          ? { to: "/b/$requestId", params: { requestId: next.id } }
          : runLink(next.id)),
        replace: true,
      })
    } else {
      onRevised(next)
    }
  }
}

function NextRunNote({
  origin,
  runId,
  children,
}: {
  origin: RequestOrigin
  runId: string | null
  children: string
}) {
  if (runId === null) return null
  return origin === "observebase" ? (
    <Link
      {...runLink(runId)}
      className="rounded-sm text-foreground underline outline-none focus-visible:ring-2 focus-visible:ring-ring"
    >
      {children}
    </Link>
  ) : (
    <span className="text-muted-foreground">{children}</span>
  )
}

function builtNothing(request: FailedRequest): boolean {
  return (
    request.build === null &&
    request.build_saved_at === null &&
    request.dashboard_id === null &&
    request.continues_id === null &&
    request.continued_by === null
  )
}

function failureHeading(request: FailedRequest): string | null {
  const origin = requestOrigin(request)
  switch (origin) {
    case "observebase":
      return request.intent === "ask" && builtNothing(request)
        ? null
        : "The dashboard could not be built."
    case "investigate":
      return null
    default:
      return "The dashboard could not be updated."
  }
}

const selfContained = new Set([
  "call_ceiling",
  "daily_spend_limit",
  "daily_run_limit",
])

function ceilingOf(usage: FailedRequest["usage"]): Ceiling | null {
  if (usage == null) return null
  const hypotheses = usage.hypotheses ?? []
  const open = hypotheses
    .filter((hypothesis) => hypothesis.status === "open")
    .map((hypothesis) => hypothesis.id.toUpperCase())
  return {
    calls: usage.call_ceiling ?? usage.call_limit ?? null,
    stage: usage.stage ?? null,
    open,
    evidence:
      usage.hypotheses === undefined
        ? null
        : hypotheses.reduce(
            (sum, hypothesis) => sum + (hypothesis.evidence?.length ?? 0),
            0
          ),
  }
}

function stoppedHeading(
  canceledBy: FailedRequest["canceled_by"],
  viewerId: string | undefined
): string {
  if (canceledBy == null) return "This run was stopped."
  if (canceledBy.id === viewerId) return "You stopped this run."
  return `${canceledBy.name === "" ? "Someone else" : canceledBy.name} stopped this run.`
}

export function TurnFailure({
  request,
  onRetried,
  opensRunsIn = "chat",
}: {
  request: FailedRequest
  onRetried: (request: ObservebaseRequest) => void
  opensRunsIn?: RunOpens
}) {
  const detailsId = useId()
  const retryRequest = useRetryRequest(request.id)
  const openNewRun = useOpenNewRun(request, onRetried, opensRunsIn)
  const buildLeft =
    request.allowed_actions.includes("continue") ||
    request.allowed_actions.includes("keep_build")
  const viewer = useMatch({ from: "/_authed", shouldThrow: false })?.context
    .principal
  const role = viewer?.role
  const admin = role !== undefined && roleAtLeast(role, "admin")
  const adminLink = failureAdminLink(request.failure_code, admin, request.model)
  const [retrying, setRetrying] = useState(false)
  const [detailsOpen, setDetailsOpen] = useState(false)
  const canResume = request.allowed_actions.includes("resume")
  const canContinue =
    request.kind === "investigate" &&
    request.allowed_actions.includes("continue")
  const canConclude =
    canContinue && request.allowed_actions.includes("conclude")
  const canRetry =
    request.allowed_actions.includes("retry") && !canResume && !canContinue
  const followedUp =
    request.continued_by !== null || request.retried_by !== null
  const stopped = request.failure_code === "canceled"
  const onDashboard = useOnDashboard(request.dashboard_id ?? "")
  const dashboardToOpen =
    request.dashboard_id !== null && !onDashboard ? request.dashboard_id : null
  const steps = request.steps
  const explained = failureSentence({
    code: request.failure_code,
    steps: steps === undefined ? null : steps.length,
    lastStepFailed: steps?.at(-1)?.status === "error",
    keepsEvidence: canResume || canContinue,
    buildLeft,
    admin,
    ceiling: ceilingOf(request.usage),
    spendLimitUsd: request.daily_spend_limit_usd,
    model: request.model,
  })
  const heading = stopped
    ? stoppedHeading(request.canceled_by, viewer?.id)
    : failureHeading(request)
  const raw = request.error === null ? null : sentence(request.error)
  const withDetails =
    !stopped &&
    explained !== null &&
    raw !== null &&
    raw.toLowerCase() !==
      failureText(request.failure_code)?.meaning.toLowerCase() &&
    !selfContained.has(request.failure_code ?? "")

  async function retry() {
    setRetrying(true)
    try {
      await openNewRun(await retryRequest.mutateAsync())
    } catch (cause) {
      toast.error(describeSubmitError(cause).message)
    } finally {
      setRetrying(false)
    }
  }

  return (
    <div
      role={stopped ? "status" : "alert"}
      className="flex flex-col gap-2 text-13"
    >
      <div className="flex flex-wrap items-center gap-2.5">
        <p className="min-w-0 flex-1 basis-[300px] wrap-anywhere">
          {heading === null ? null : (
            <span className="font-medium">{heading} </span>
          )}
          {stopped ? null : (
            <span>
              {explained?.where ??
                sentence(request.error ?? "The request failed")}
            </span>
          )}
          {explained === null || explained.next === "" ? null : (
            <span> {explained.next}</span>
          )}
        </p>
        <>
          {followedUp ? (
            <>
              <NextRunNote
                origin={requestOrigin(request)}
                runId={request.continued_by}
              >
                Continued in a new run
              </NextRunNote>
              <NextRunNote
                origin={requestOrigin(request)}
                runId={request.retried_by}
              >
                Tried again in a new run
              </NextRunNote>
            </>
          ) : null}
          {canResume ? (
            <ResumeButton
              request={request}
              onResumed={(next) => void openNewRun(next)}
            />
          ) : null}
          {canConclude ? (
            <ConcludeStoppedButton
              request={request}
              onConcluded={(next) => void openNewRun(next)}
            />
          ) : null}
          {canContinue ? (
            <ContinueButton
              request={request}
              onContinued={(next) => void openNewRun(next)}
            />
          ) : null}
          {canRetry ? (
            <RetryButton busy={retrying} onClick={() => void retry()}>
              Try again
            </RetryButton>
          ) : null}
          {dashboardToOpen !== null ? (
            <OpenDashboardLink
              dashboardId={dashboardToOpen}
              variant="outline"
            />
          ) : null}
          {adminLink === null ? null : (
            <Link
              to={adminLink.to}
              hash={adminLink.hash}
              className={cn(buttonVariants({ variant: "ghost", size: "sm" }))}
            >
              {adminLink.label}
            </Link>
          )}
          {withDetails ? (
            <Button
              variant="ghost"
              size="sm"
              aria-expanded={detailsOpen}
              aria-controls={detailsId}
              onClick={() => setDetailsOpen(!detailsOpen)}
            >
              Details
            </Button>
          ) : null}
        </>
      </div>
      {withDetails ? (
        <div
          id={detailsId}
          hidden={!detailsOpen}
          className="rounded-card bg-canvas px-3 py-2 font-mono text-xs wrap-anywhere text-muted-foreground"
        >
          <p>{raw}</p>
          {request.failure_code === null ? null : (
            <p>Code {request.failure_code}</p>
          )}
        </div>
      ) : null}
    </div>
  )
}

export function Stalled({
  message,
  retrying,
  onRetry,
}: {
  message: string
  retrying: boolean
  onRetry: () => void
}) {
  return (
    <div
      role="alert"
      className="flex flex-wrap items-center justify-between gap-3 text-13 text-destructive"
    >
      <p className="min-w-0 wrap-anywhere">
        Progress stopped updating. {sentence(message)}
      </p>
      <RetryButton busy={retrying} onClick={onRetry}>
        Retry
      </RetryButton>
    </div>
  )
}
