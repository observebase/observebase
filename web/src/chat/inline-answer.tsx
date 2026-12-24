import { useId, useMemo, useState, type ReactNode } from "react"
import { useRouteContext } from "@tanstack/react-router"

import { sentence } from "@/api/errors"
import { AgentAnswerText } from "@/answers/agent-answer-text"
import { EvidencePanel } from "@/answers/evidence-panel"
import { evidencePanels, type Answer } from "@/answers/queries"
import { FigureText } from "@/answers/figure-text"
import { evidenceItems, type EvidenceItem } from "@/runs/claims-model"
import { useRailRoute } from "@/runs/evidence-context"
import { citeButtonClass } from "@/components/cite-chip"
import { evidenceNumeral } from "@/conversation/thread-answer-model"
import { cardsShown } from "@/signals/result-model"
import { ResultCards } from "@/signals/result-cards"
import type { ExplorerOrigin } from "@/signals/result-model"
import { arrivingClass, Fold } from "@/components/motion"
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

const evidenceHeight = 180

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
  const [shown, setShown] = useState<string | null>(null)
  const [lastShown, setLastShown] = useState(shown)
  if (shown !== null && shown !== lastShown) setLastShown(shown)
  const arrived = useArrival(
    runId,
    request !== undefined && isWorking(request.state)
  )
  const evidenceId = useId()
  const rail = useRailRoute()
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
  const visible = panels.flatMap((panel, index) =>
    items[index]?.id === lastShown ? [{ panel, item: items[index] }] : []
  )
  const pick = (id: string) => {
    if (rail !== null) rail.pick(request.id, id)
    else setShown(shown === id ? null : id)
  }
  return (
    <div className={cn("mt-1 flex flex-col gap-2", arrived && arrivingClass)}>
      <AnswerText
        finding={finding}
        items={items}
        picked={shown}
        onPick={pick}
      />
      <ExistingMatches
        matches={finding.existing ?? []}
        prompt={own && request.dashboard_id === null ? runWords(request) : null}
        request={request}
      />
      <ResultCards cards={cards} origin={origin} />
      {items.length === 0 ? null : (
        <div className="flex flex-wrap gap-1.5">
          {items.map((item) => (
            <button
              key={item.id}
              type="button"
              aria-pressed={shown === item.id}
              aria-controls={evidenceId}
              onClick={() => pick(item.id)}
              className="inline-flex h-[26px] items-center gap-1.5 rounded-control bg-muted px-2 text-xs outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring aria-pressed:bg-primary-container"
            >
              <span className="font-mono font-semibold text-on-primary-container">
                {evidenceNumeral(item.label)}
              </span>
              {item.title}
            </button>
          ))}
        </div>
      )}
      <Fold open={shown !== null && visible.length > 0}>
        <div id={evidenceId} className="flex flex-col gap-2">
          {visible.map(({ panel, item }) => (
            <EvidencePanel
              key={panel.id}
              answerId={finding.id}
              panel={panel}
              from={item.from}
              to={item.to}
              height={evidenceHeight}
            />
          ))}
        </div>
      </Fold>
      <BesideSwitcher switcher={switcher}>
        <RunLine kind={runKind} request={request} onOpen={onOpenRun} />
      </BesideSwitcher>
      <div className="flex flex-wrap items-center gap-1.5 empty:hidden">
        <SavedWork request={request} applies={own && !request.read_only} />
      </div>
    </div>
  )
}
