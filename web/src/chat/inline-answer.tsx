import { useMemo, type ReactNode } from "react"
import { useRouteContext } from "@tanstack/react-router"

import { sentence } from "@/api/errors"
import { AgentAnswerText } from "@/answers/agent-answer-text"
import { EvidenceList, useEvidenceFolds } from "@/answers/evidence-list"
import { evidencePanels, type Answer } from "@/answers/queries"
import { FigureText } from "@/answers/figure-text"
import { evidenceItems, type EvidenceItem } from "@/runs/claims-model"
import { citeButtonClass } from "@/components/cite-chip"
import { evidenceNumeral } from "@/conversation/thread-answer-model"
import { cardsShown } from "@/signals/result-model"
import { ResultCards } from "@/signals/result-cards"
import type { ExplorerOrigin } from "@/signals/result-model"
import { arrivingClass } from "@/components/motion"
import { cn } from "@/lib/utils"
import {
  useObservebaseRequest,
  type ObservebaseRequest,
} from "@/observebase/queries"
import { draftOutcome } from "@/observebase/draft"
import { runWords } from "@/observebase/run-words"

import { ApplyProposal } from "./apply-proposal"
import { DraftOutcomeView } from "./draft-outcome"
import { useArrival } from "./arrival"
import { isWorking } from "./chat-messages"
import { ExistingMatches } from "./existing-matches"
import { OpenSavedDashboard } from "./open-saved-dashboard"
import { LiveRun, RunLine } from "./run-line"

function CiteChip({
  item,
  picked,
  onPick,
}: {
  item: EvidenceItem | undefined
  picked: boolean
  onPick: () => void
}) {
  const numeral = evidenceNumeral(item?.label ?? "")
  return (
    <button
      type="button"
      aria-pressed={picked}
      aria-label={
        item === undefined
          ? `Evidence ${numeral}`
          : `Evidence ${numeral}: ${item.title}`
      }
      onClick={onPick}
      className={cn(citeButtonClass, "mx-0.5 align-[1px]")}
    >
      {numeral}
    </button>
  )
}

function AnswerText({
  finding,
  items,
  picked,
  onPick,
}: {
  finding: Answer
  items: readonly EvidenceItem[]
  picked: string | null
  onPick: (id: string) => void
}) {
  const claims = finding.claims ?? []
  if (claims.length === 0) {
    return (
      <div className="text-sm leading-[1.6]">
        <AgentAnswerText markdown={finding.markdown} />
      </div>
    )
  }
  return (
    <p className="text-sm leading-[1.6] wrap-anywhere">
      {claims.map((claim, index) => (
        <span key={index}>
          {index === 0 ? "" : " "}
          <FigureText text={claim.text} />
          {claim.inferred
            ? null
            : claim.evidence.map((id) => (
                <CiteChip
                  key={id}
                  item={items.find((entry) => entry.id === id)}
                  picked={picked === id}
                  onPick={() => onPick(id)}
                />
              ))}
        </span>
      ))}
    </p>
  )
}

function SavedWork({
  request,
  applies,
}: {
  request: ObservebaseRequest
  applies: boolean
}) {
  const proposalId =
    applies && request.result_kind === "proposal" ? request.proposal_id : null
  return (
    <>
      {proposalId === null ? null : <ApplyProposal proposalId={proposalId} />}
      <OpenSavedDashboard run={request} size="sm" />
    </>
  )
}

function BesideSwitcher({
  switcher,
  children,
}: {
  switcher: ReactNode
  children: ReactNode
}) {
  if (switcher === undefined) return children
  return (
    <div className="flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1">
      {children}
      {switcher}
    </div>
  )
}

export function InlineAnswer({
  runId,
  runKind,
  origin,
  body,
  onOpenRun,
  stoppable = true,
  switcher,
}: {
  runId: string
  runKind: string
  origin: ExplorerOrigin | null
  body: string
  onOpenRun?: (() => void) | undefined
  stoppable?: boolean
  switcher?: ReactNode
}) {
  const { principal } = useRouteContext({ from: "/_authed" })
  const request = useObservebaseRequest(runId).data
  const folds = useEvidenceFolds()
  const arrived = useArrival(
    runId,
    request !== undefined && isWorking(request.state)
  )
  const finding = request?.finding ?? null
  const panels = useMemo(
    () => (finding === null ? [] : evidencePanels(finding)),
    [finding]
  )
  const items = useMemo(
    () => (finding === null ? [] : evidenceItems(finding)),
    [finding]
  )

  if (request === undefined) {
    return (
      <div className="flex flex-col gap-2">
        <p className="text-sm leading-[1.55] whitespace-pre-wrap">{body}</p>
        {switcher}
      </div>
    )
  }
  if (isWorking(request.state)) {
    return (
      <BesideSwitcher switcher={switcher}>
        <LiveRun request={request} stoppable={stoppable} onOpen={onOpenRun} />
      </BesideSwitcher>
    )
  }
  const cards = cardsShown(request.results, runKind)
  const own = request.requested_by.id === principal.id
  const draft = draftOutcome(request)
  if (finding === null) {
    return (
      <div className={cn("flex flex-col gap-2", arrived && arrivingClass)}>
        {request.state === "canceled" ||
        (draft !== null && draft.kind !== "kept") ? null : (
          <p className="text-sm leading-[1.55] wrap-anywhere whitespace-pre-wrap">
            {request.error === null ? body : sentence(request.error)}
          </p>
        )}
        <DraftOutcomeView run={request} mayAct={own && !request.read_only} />
        <ResultCards cards={cards} origin={origin} />
        <BesideSwitcher switcher={switcher}>
          <RunLine kind={runKind} request={request} onOpen={onOpenRun} />
        </BesideSwitcher>
        <div className="flex flex-wrap items-center gap-1.5 empty:hidden">
          <SavedWork request={request} applies={own && !request.read_only} />
        </div>
      </div>
    )
  }
  return (
    <div className={cn("mt-1 flex flex-col gap-2", arrived && arrivingClass)}>
      <AnswerText
        finding={finding}
        items={items}
        picked={folds.picked}
        onPick={folds.pick}
      />
      <ExistingMatches
        matches={finding.existing ?? []}
        prompt={own && request.dashboard_id === null ? runWords(request) : null}
        request={request}
      />
      <ResultCards cards={cards} origin={origin} />
      <EvidenceList
        answerId={finding.id}
        items={items}
        panels={panels}
        folds={folds}
      />
      <BesideSwitcher switcher={switcher}>
        <RunLine kind={runKind} request={request} onOpen={onOpenRun} />
      </BesideSwitcher>
      <div className="flex flex-wrap items-center gap-1.5 empty:hidden">
        <SavedWork request={request} applies={own && !request.read_only} />
      </div>
    </div>
  )
}
