import type { ReactNode } from "react"
import { useRouteContext } from "@tanstack/react-router"

import { AgentAnswerText } from "@/answers/agent-answer-text"
import { foundNothing } from "@/signals/result-model"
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

import { AnswerButtons } from "./answer-buttons"
import type { AnswerPlace } from "./answer-place"
import { AnswerText } from "./answer-text"
import { DraftOutcomeView } from "./draft-outcome"
import { useArrival } from "./arrival"
import { isWorking } from "./chat-messages"
import { ExistingMatches } from "./existing-matches"
import { LiveRun, RunLine } from "./run-line"
import { aimRun } from "./run-panel/run-target"
import { TurnFailure } from "./turn-failure"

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

function AnswerOrFailure({
  request,
  runKind,
  body,
  onRetried,
}: {
  request: ObservebaseRequest
  runKind: string
  body: string
  onRetried: (next: ObservebaseRequest) => void
}) {
  const draft = draftOutcome(request)
  const results = request.results ?? []
  if (draft !== null && draft.kind !== "kept") return null
  if (request.error === null) {
    const cardsSayIt =
      runKind === "search" && results.length > 0 && results.every(foundNothing)
    return cardsSayIt ? null : <AgentAnswerText markdown={body} />
  }
  return (
    <TurnFailure request={request} onRetried={onRetried} opensRunsIn="here" />
  )
}

export function InlineAnswer({
  runId,
  runKind,
  origin,
  body,
  at,
  onOpenRun,
  onRetried,
  stoppable = true,
  switcher,
  startedThreads = false,
}: {
  runId: string
  runKind: string
  origin: ExplorerOrigin | null
  body: string
  at: AnswerPlace
  onOpenRun?: (() => void) | undefined
  onRetried: (next: ObservebaseRequest) => void
  stoppable?: boolean
  switcher?: ReactNode
  startedThreads?: boolean
}) {
  const { principal } = useRouteContext({ from: "/_authed" })
  const request = useObservebaseRequest(runId).data
  const arrived = useArrival(
    runId,
    request !== undefined && isWorking(request.state)
  )
  const finding = request?.finding ?? null

  const openAt =
    onOpenRun === undefined
      ? undefined
      : (evidenceId: string | null) => {
          aimRun(runId, evidenceId)
          onOpenRun()
        }
  const openTrace = openAt === undefined ? undefined : () => openAt(null)

  if (request === undefined) {
    return (
      <div className="flex flex-col gap-2">
        <AgentAnswerText markdown={body} />
        {switcher}
      </div>
    )
  }
  if (isWorking(request.state)) {
    return (
      <BesideSwitcher switcher={switcher}>
        <LiveRun request={request} stoppable={stoppable} onOpen={openTrace} />
      </BesideSwitcher>
    )
  }
  const own = request.requested_by.id === principal.id
  if (finding === null) {
    return (
      <div className={cn("flex flex-col gap-2", arrived && arrivingClass)}>
        <AnswerOrFailure
          runKind={runKind}
          request={request}
          body={body}
          onRetried={onRetried}
        />
        <DraftOutcomeView run={request} mayAct={own && !request.read_only} />
        <ResultCards cards={request.results} origin={origin} />
        <AnswerButtons finding={null} request={request} at={at} />
        <BesideSwitcher switcher={switcher}>
          <RunLine kind={runKind} request={request} onOpen={openTrace} />
        </BesideSwitcher>
      </div>
    )
  }
  return (
    <div className={cn("mt-1 flex flex-col gap-2", arrived && arrivingClass)}>
      <AnswerText finding={finding} onPick={(id) => openAt?.(id)} />
      <ExistingMatches
        matches={finding.existing ?? []}
        prompt={own && request.dashboard_id === null ? runWords(request) : null}
        request={request}
      />
      <ResultCards cards={request.results} origin={origin} />
      <AnswerButtons finding={finding} request={request} at={at} />
      {startedThreads ? (
        switcher
      ) : (
        <BesideSwitcher switcher={switcher}>
          <RunLine kind={runKind} request={request} onOpen={openTrace} />
        </BesideSwitcher>
      )}
    </div>
  )
}
