import { Link, useRouteContext } from "@tanstack/react-router"
import { LayoutDashboardIcon, NotebookTextIcon } from "lucide-react"

import type { Answer } from "@/answers/queries"
import { Button, buttonVariants } from "@/components/ui/button"
import {
  defaultDelivery,
  deliveryGate,
  reviseBlock,
  ungated,
} from "@/conversation/delivery"
import { useLatestChange } from "@/dashboards/permissions"
import { useOnDashboard } from "@/dashboards/use-on-dashboard"
import { dashboardLink, observationLink } from "@/lib/links"
import { cn } from "@/lib/utils"
import { useAgentInfo, type ObservebaseRequest } from "@/observebase/queries"
import { savedDashboardOf } from "@/observebase/run-page"
import { maySaveAnswer } from "@/observebase/save-answer-access"

import { answerButtons, type AnswerButton } from "./answer-buttons-model"
import type { AnswerPlace, AnswerSubject } from "./answer-place"
import { ApplyProposal } from "./apply-proposal"
import { useKeepAnswer } from "./keep-answer"
import { ReviseDashboard } from "./revise-dashboard"

const buttonClass = "narrow:h-11"
const linkClass = cn(
  buttonVariants({ variant: "outline", size: "sm" }),
  buttonClass
)

function SaveToObservation({
  requestId,
  subject,
}: {
  requestId: string
  subject: AnswerSubject
}) {
  const { busy, keep } = useKeepAnswer(requestId, subject)
  return (
    <Button
      type="button"
      variant="outline"
      size="sm"
      className={buttonClass}
      disabled={busy}
      aria-busy={busy}
      onClick={keep}
    >
      <NotebookTextIcon aria-hidden="true" />
      Save to observation
    </Button>
  )
}

function useRevisedDashboard(
  finding: Answer | null,
  request: ObservebaseRequest | undefined,
  { subject, place, mayReply, gate: placeGate }: AnswerPlace,
  own: boolean
): string | null {
  const available = useAgentInfo().data?.available
  const dashboardId =
    (subject?.kind === "dashboard" ? subject.id : null) ??
    request?.dashboard_id ??
    null
  const gate =
    placeGate ??
    deliveryGate(
      { ...ungated, agentAvailable: available },
      defaultDelivery(place, "")
    )
  const builtin = place.kind !== "thread" || place.agent?.kind === "builtin"
  const mayAsk =
    finding?.suggested_change != null &&
    (mayReply ?? own) &&
    reviseBlock(gate, builtin) === null
  const change = useLatestChange(mayAsk ? dashboardId : null)
  return mayAsk && change !== undefined && change.content !== "none"
    ? dashboardId
    : null
}

function isOwn(request: ObservebaseRequest, userId: string): boolean {
  return request.requested_by.id === userId && !request.read_only
}

function hasEvidence(finding: Answer | null): boolean {
  return finding !== null && finding.evidence.length > 0
}

export function AnswerButtons({
  finding,
  request,
  at,
}: {
  finding: Answer | null
  request: ObservebaseRequest | undefined
  at: AnswerPlace
}) {
  const { principal } = useRouteContext({ from: "/_authed" })
  const own = request !== undefined && isOwn(request, principal.id)
  const saved = request === undefined ? null : savedDashboardOf(request)
  const onSaved = useOnDashboard(saved ?? "")
  const requestId = request?.id ?? finding?.agent_request_id ?? null
  const buttons = answerButtons({
    proposalId:
      request?.result_kind === "proposal" ? request.proposal_id : null,
    revises: useRevisedDashboard(finding, request, at, own),
    savedDashboardId: onSaved ? null : saved,
    observationId: finding?.observation_id ?? null,
    discussedId: at.subject?.kind === "observation" ? at.subject.id : null,
    canSave:
      requestId !== null &&
      hasEvidence(finding) &&
      (at.canSave ??
        (request !== undefined && maySaveAnswer(request, principal))),
  })
  if (buttons.length === 0) return null

  function draw(button: AnswerButton) {
    switch (button.kind) {
      case "proposal":
        return (
          <ApplyProposal
            key="proposal"
            proposalId={button.proposalId}
            look="button"
            className={buttonClass}
          />
        )
      case "revise":
        return finding === null ? null : (
          <ReviseDashboard
            key="revise"
            answerId={finding.id}
            dashboardId={button.dashboardId}
            place={at.place}
            onRevised={at.onRevised}
            className={buttonClass}
          />
        )
      case "dashboard":
        return (
          <Link
            key="dashboard"
            {...dashboardLink(button.dashboardId)}
            className={linkClass}
          >
            <LayoutDashboardIcon aria-hidden="true" />
            Open dashboard
          </Link>
        )
      case "save":
        return requestId === null ? null : (
          <SaveToObservation
            key="save"
            requestId={requestId}
            subject={at.subject}
          />
        )
      case "saved":
        return (
          <Link
            key="saved"
            {...observationLink(button.observationId)}
            className={linkClass}
          >
            <NotebookTextIcon aria-hidden="true" />
            Open observation
          </Link>
        )
    }
  }
  return (
    <div className="flex flex-wrap items-center gap-2 empty:hidden">
      {buttons.map(draw)}
    </div>
  )
}
