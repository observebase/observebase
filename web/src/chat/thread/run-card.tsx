import { useRouteContext } from "@tanstack/react-router"
import { CheckIcon, ChevronRightIcon, MinusIcon } from "lucide-react"

import { AgentAnswerText } from "@/answers/agent-answer-text"
import { ClaimText } from "@/answers/claim-text"
import type { Answer } from "@/answers/queries"
import {
  datasourceNames,
  evidenceItems,
  leadSentence,
  ruledOutItems,
  type EvidenceItem,
} from "@/runs/claims-model"
import { windowText } from "@/runs/run-record"
import { sameWindow } from "@/runs/step-model"
import { citeButtonClass } from "@/components/cite-chip"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { evidenceNumeral } from "@/conversation/thread-answer-model"
import { cn } from "@/lib/utils"
import {
  useModelCatalogue,
  useObservebaseRequest,
  type ObservebaseRequest,
} from "@/observebase/queries"
import { StepRerunButton } from "@/observebase/request-actions"
import { answerOutcome } from "@/observebase/run-words"
import { maySaveAnswer } from "@/observebase/save-answer-access"
import { cardsShown, type ExplorerOrigin } from "@/signals/result-model"
import { ResultCards } from "@/signals/result-cards"

import { ApplyProposal } from "../apply-proposal"
import { DraftOutcomeView } from "../draft-outcome"
import { LiveRun } from "../run-line"
import { OpenSavedDashboard } from "../open-saved-dashboard"
import { useKeepAnswer } from "../keep-answer"
import { TurnFailure } from "../turn-failure"
import { StateMark } from "./thread-line"
import type { ThreadLineState } from "./thread-line-state"
import { runCardMeta, threadWorking } from "./thread-model"

export type ThreadSubject = { kind: string; id: string | null } | undefined

const confidenceWords = {
  high: "High confidence",
  medium: "Medium confidence",
  low: "Low confidence",
} as const

function Cite({
  id,
  items,
  onCite,
}: {
  id: string
  items: readonly EvidenceItem[]
  onCite: (evidenceId: string) => void
}) {
  const item = items.find((entry) => entry.id === id)
  const numeral = evidenceNumeral(item?.label ?? "")
  return (
    <button
      type="button"
      aria-label={`Evidence ${numeral}`}
      onClick={() => onCite(id)}
      className={cn(citeButtonClass, "mx-0.5 align-[1px]")}
    >
      {numeral}
    </button>
  )
}

function Claims({
  finding,
  onCite,
}: {
  finding: Answer
  onCite: (evidenceId: string) => void
}) {
  const claims = finding.claims ?? []
  const items = evidenceItems(finding)
  if (claims.length === 0) {
    return (
      <div className="text-sm leading-[1.55]">
        <AgentAnswerText markdown={finding.markdown} />
      </div>
    )
  }
  const lead = leadSentence(finding)
  return (
    <>
      {lead === null ? null : (
        <p className="text-sm leading-[1.55] wrap-anywhere">
          <ClaimText text={lead} />
        </p>
      )}
      <ul className="m-0 mb-2.5 flex list-disc flex-col gap-1.5 pl-[18px] text-sm leading-[1.55]">
        {claims.map((claim, index) => (
          <li key={index}>
            <ClaimText text={claim.text} />{" "}
            {claim.inferred ? (
              <Badge>Inferred</Badge>
            ) : (
              claim.evidence.map((id) => (
                <Cite key={id} id={id} items={items} onCite={onCite} />
              ))
            )}
          </li>
        ))}
      </ul>
    </>
  )
}

function Coverage({ finding }: { finding: Answer }) {
  const names = datasourceNames(finding)
  const checked = (finding.checked ?? []).map((uid) => names.get(uid) ?? uid)
  const notChecked = (finding.not_checked ?? []).map((item) =>
    item.datasource === null
      ? item.name
      : (names.get(item.datasource) ?? item.name)
  )
  if (checked.length === 0 && notChecked.length === 0) return null
  return (
    <div className="flex flex-wrap gap-x-3.5 gap-y-1 border-t pt-2.5 text-xs text-muted-foreground">
      {checked.length === 0 ? null : <span>Checked: {checked.join(", ")}</span>}
      {notChecked.length === 0 ? null : (
        <span>Not checked: {notChecked.join(", ")}</span>
      )}
    </div>
  )
}

function KeepAnswer({
  requestId,
  subject,
}: {
  requestId: string
  subject: ThreadSubject
}) {
  const { label, busy, keep } = useKeepAnswer(requestId, subject)
  return (
    <Button
      type="button"
      size="sm"
      disabled={busy}
      aria-busy={busy}
      onClick={keep}
    >
      {label}
    </Button>
  )
}

function AnswerSection({
  request,
  finding,
  origin,
  subject,
  onCite,
  onRerun,
}: {
  request: ObservebaseRequest
  finding: Answer
  origin: ExplorerOrigin
  subject: ThreadSubject
  onCite: (evidenceId: string) => void
  onRerun: (next: ObservebaseRequest) => void
}) {
  const { principal } = useRouteContext({ from: "/_authed" })
  const ruledOut = ruledOutItems(finding)
  const window = windowText({
    from: finding.from,
    to: finding.to,
    as_of: finding.as_of,
    scope: request.scope ?? null,
  })
  const rerunWindow = sameWindow(request)
  const saves =
    finding.observation_id === null && maySaveAnswer(request, principal)
  return (
    <section
      aria-label="Answer"
      className="mt-2 flex flex-col gap-2 rounded-card border bg-card px-4 py-3.5"
    >
      <div className="flex flex-wrap items-center gap-2">
        <Badge variant="ok">
          <CheckIcon aria-hidden="true" />
          {answerOutcome(finding.no_incident)}
        </Badge>
        {finding.confidence == null ? null : (
          <Badge>{confidenceWords[finding.confidence]}</Badge>
        )}
        {window === null ? null : (
          <span className="ml-auto text-xs whitespace-nowrap text-muted-foreground">
            {window}
          </span>
        )}
      </div>
      <h3 className="m-0 text-base leading-[1.35] font-semibold">
        {finding.title}
      </h3>
      <Claims finding={finding} onCite={onCite} />
      {ruledOut.length === 0 ? null : (
        <div>
          <div className="mb-1 text-xs font-medium text-muted-foreground">
            Ruled out
          </div>
          <ul className="m-0 flex list-none flex-col gap-0.5 p-0 text-13">
            {ruledOut.map((item) => (
              <li key={item.text} className="flex gap-2">
                <MinusIcon
                  aria-hidden="true"
                  className="mt-[3px] size-3.5 flex-none text-muted-foreground"
                />
                <s className="text-muted-foreground">{item.text}</s>
              </li>
            ))}
          </ul>
        </div>
      )}
      <ResultCards
        cards={cardsShown(request.results, request.kind)}
        origin={origin}
      />
      <Coverage finding={finding} />
      <div className="flex flex-wrap gap-1.5 pt-1">
        {saves ? <KeepAnswer requestId={request.id} subject={subject} /> : null}
        {rerunWindow === null ? null : (
          <StepRerunButton
            request={request}
            label="Re-run"
            window={rerunWindow}
            quiet
            onRerun={onRerun}
          />
        )}
      </div>
    </section>
  )
}

function endedState(state: string): ThreadLineState {
  if (state === "failed") return "failed"
  return state === "canceled" ? "idle" : "done"
}

function UnansweredResult({
  request,
  onRetried,
}: {
  request: ObservebaseRequest
  onRetried: (next: ObservebaseRequest) => void
}) {
  const { principal } = useRouteContext({ from: "/_authed" })
  const mayAct = request.requested_by.id === principal.id && !request.read_only
  if (request.error !== null) {
    return (
      <TurnFailure request={request} onRetried={onRetried} opensRunsIn="here" />
    )
  }
  return (
    <div className="mt-1 flex flex-col items-start gap-2 empty:hidden">
      <DraftOutcomeView run={request} mayAct={mayAct} />
      {mayAct &&
      request.result_kind === "proposal" &&
      request.proposal_id !== null ? (
        <ApplyProposal proposalId={request.proposal_id} />
      ) : null}
    </div>
  )
}

export function RunCard({
  runId,
  origin,
  subject,
  onCite,
  onOpenTrace,
  onRerun,
}: {
  runId: string
  origin: ExplorerOrigin
  subject: ThreadSubject
  onCite: (evidenceId: string) => void
  onOpenTrace: () => void
  onRerun: (next: ObservebaseRequest) => void
}) {
  const request = useObservebaseRequest(runId).data
  const models = useModelCatalogue().data?.models ?? []
  if (request === undefined) return null
  if (threadWorking(request))
    return <LiveRun request={request} stoppable={false} onOpen={onOpenTrace} />
  const finding = request.finding
  return (
    <div className="flex flex-col">
      {request.steps.length === 0 ? null : (
        <button
          type="button"
          title="Open the trace"
          onClick={onOpenTrace}
          className="-mx-2 flex min-h-8 w-[calc(100%+1rem)] items-center gap-2 rounded-control px-2 py-1 text-left text-13 text-muted-foreground outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring"
        >
          <StateMark state={endedState(request.state)} />
          <span className="min-w-0 truncate">
            {runCardMeta(request, models)}
          </span>
          <ChevronRightIcon
            aria-hidden="true"
            className="ml-auto size-3.5 flex-none"
          />
        </button>
      )}
      {finding === null ? (
        <UnansweredResult request={request} onRetried={onRerun} />
      ) : (
        <AnswerSection
          request={request}
          finding={finding}
          origin={origin}
          subject={subject}
          onCite={onCite}
          onRerun={onRerun}
        />
      )}
      <OpenSavedDashboard run={request} size="sm" className="mt-2 self-start" />
    </div>
  )
}
