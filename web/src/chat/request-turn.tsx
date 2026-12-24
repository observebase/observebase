import { couldNotLoad } from "@/lib/copy"
import { roleAtLeast } from "@/lib/roles"
import { useQuery } from "@tanstack/react-query"
import { useRouteContext } from "@tanstack/react-router"
import {
  ChevronDownIcon,
  ClockIcon,
  CopyIcon,
  EllipsisIcon,
  PencilIcon,
} from "lucide-react"
import { useMemo, useState, type ReactNode } from "react"
import { toast } from "sonner"

import { Button } from "@/components/ui/button"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { useNarrow } from "@/lib/use-narrow"
import { cn } from "@/lib/utils"

import { AnswerCard } from "@/conversation/answer-card"
import {
  defaultDelivery,
  deliveryGate,
  reviseBlock,
  ungated,
  type Place,
} from "@/conversation/delivery"
import type { Subject } from "@/conversation/send-plan"
import { useReviseAnswer } from "@/conversation/use-revise-answer"
import { StatusIcon } from "@/components/status-label"
import {
  buildStatusText,
  planChangeText,
  type BuildProgress,
} from "@/observebase/build"
import type { Step } from "@/observebase/request-model"
import {
  costText,
  shortRequestId,
  stepSummary,
} from "@/observebase/conversation"
import {
  isTerminal,
  observebaseRequestQuery,
  type ObservebaseRequest,
  stopsPolling,
  useAgentInfo,
  usePollFailures,
} from "@/observebase/queries"
import {
  ConcludeButton,
  RerunControl,
  RunStopButton,
} from "@/observebase/request-actions"
import { requestOrigin, type OriginFields } from "@/observebase/request-origin"
import { runWords } from "@/observebase/run-words"
import { useRunEvents } from "@/observebase/use-run-events"
import { useSettledRefresh } from "@/observebase/use-settled-refresh"

import {
  BudgetTrack,
  LeadingHypothesisBlock,
  RailButtons,
  RunByline,
  RunKindChip,
  RunStateChip,
  RunTitle,
  shownState,
  StageTrack,
} from "@/runs/run-parts"
import {
  CurrentStep,
  problemSteps,
  StepRows,
  StepTicks,
  useElapsed,
  type StepRerun,
} from "@/runs/step-rows"
import { evidenceItems } from "@/runs/claims-model"
import { EditRequestForm, type RequestEdit } from "@/runs/edit-request"
import { RunProposal } from "@/runs/run-proposal"
import {
  useFoldsIntoNewer,
  useVersionsView,
  VersionsStrip,
  VersionTabs,
} from "@/runs/versions-strip"
import {
  evidenceSoFar,
  hypothesisLabel,
  isPartialAnswer,
  leadingHypothesis,
  runKindOf,
  runMetaText,
  runStateOf,
  stepTally,
  windowText,
  waitingText,
} from "@/runs/run-record"
import { RunEvidenceContext } from "@/runs/evidence-context"
import { SavedAnswerCard } from "@/answers/saved-answer-card"
import { evidencePanels, type Answer } from "@/answers/queries"

import { AskOnDashboard } from "./ask-on-dashboard"
import { ExistingMatches } from "./existing-matches"
import { useAskAdmin } from "./ask-admin"
import { BuildCard } from "./build-card"
import { DraftOutcomeView } from "./draft-outcome"
import { ResultCard } from "./result-card"
import { RunContext } from "./run-context"
import { StepTimeline, type AnswerTarget } from "./step-timeline"
import {
  RetryButton,
  Stalled,
  TurnFailure,
  useOpenNewRun,
} from "./turn-failure"
import {
  formatRunDuration,
  mayHaveFinding,
  noFindingText,
  resultFinishedAt,
  showsWorkingRow,
  tookText,
} from "./turn-model"

const reconnectingAfterFailures = 2

export type TurnSummary = OriginFields & {
  id: string
  prompt: string
  redacted: boolean
  investigation: boolean
  status: "queued" | "running" | "succeeded" | "failed"
  state: ObservebaseRequest["state"]
  result_kind: ObservebaseRequest["result_kind"]
  allowed_actions: ObservebaseRequest["allowed_actions"]
  dashboard_id: string | null
  result_version: number | null
  error: string | null
  panel_id: string | null
  requested_by: { id: string; name: string }
  created_at: string
  started_at: string | null
  finished_at: string | null
  waits_until?: string | null | undefined
  failure_code: string | null
  canceled_by?: ObservebaseRequest["canceled_by"]
  build: BuildProgress | null
  build_saved_at: string | null
  continues_id: string | null
  continued_by: string | null
  retried_by: string | null
  continue_note: string | null
  proposal_id?: string | null | undefined
  draft?: ObservebaseRequest["draft"]
  from?: string | null
  to?: string | null
  context?: ObservebaseRequest["context"]
}

type Props = {
  summary: TurnSummary
  dashboardTitle?: string | undefined
  loadSteps: boolean
  onRetried: (request: ObservebaseRequest) => void
  buildOnScreen?: boolean
  latest?: boolean
  answerActions?: ReactNode
  about?: Subject | null
  edit?: RequestEdit | undefined
}

export function ChatAnswer({
  request,
  finding,
  own,
  about,
  onRevised,
  reviseNote,
  actions,
}: {
  request: ObservebaseRequest
  finding: Answer
  own: boolean
  about: Subject | null
  onRevised: (next: ObservebaseRequest) => Promise<void>
  reviseNote?: string
  actions?: ReactNode
}) {
  const dashboardId = request.dashboard_id
  const revised: Subject | null =
    dashboardId === null ? null : { kind: "dashboard", id: dashboardId }
  const subject = revised ?? about
  const agent = useAgentInfo()
  const mayRevise = own && !request.read_only && revised !== null
  const place: Place = { kind: "chat", chatId: request.chat_id }
  const gate = deliveryGate(
    { ...ungated, agentAvailable: agent.data?.available },
    defaultDelivery(place, "")
  )

  const { revise, pending } = useReviseAnswer({
    subject,
    place,
    revised,
    answerId: finding.id,
    onSent: async (sent) => {
      if (sent.via !== "chat") return
      try {
        await onRevised(sent.request)
      } catch {
        toast.error(
          "The revision was asked for, but the chat could not open it. Reload the page to see it."
        )
      }
    },
  })

  return (
    <AnswerCard
      finding={finding}
      requestId={request.id}
      canSave={own}
      revise={
        mayRevise
          ? {
              onRevise: revise,
              pending,
              blocked: reviseBlock(gate, true),
              note: reviseNote,
              dashboardId: revised.id,
            }
          : undefined
      }
      chatId={request.chat_id ?? undefined}
      actions={actions}
      menu
    />
  )
}

function RunEvidence({
  requestId,
  finding,
  children,
}: {
  requestId: string
  finding: Answer
  children: ReactNode
}) {
  const panels = useMemo(() => evidencePanels(finding), [finding])
  const value = useMemo(
    () => ({ requestId, finding, panels }),
    [requestId, finding, panels]
  )
  return <RunEvidenceContext value={value}>{children}</RunEvidenceContext>
}

function isActive(status: TurnSummary["status"]): boolean {
  return status === "queued" || status === "running"
}

export function workingText(
  request: Pick<TurnSummary, "dashboard_id" | "build">,
  dashboardTitle: string | undefined
): string {
  if (dashboardTitle !== undefined) return `Revising ${dashboardTitle}`
  if (request.dashboard_id !== null) return "Revising the dashboard"
  return request.build === null
    ? "Working on your request"
    : "Building the dashboard"
}

function Sender({ summary }: { summary: TurnSummary }) {
  const fromDashboard =
    requestOrigin(summary) === "comment" || summary.panel_id !== null
  if (!fromDashboard) return null
  return (
    <p className="text-xs text-muted-foreground">Sent from the dashboard</p>
  )
}

function ContinuedFrom({ summary }: { summary: TurnSummary }) {
  if (summary.continues_id === null) return null
  return (
    <>
      <p className="text-xs text-muted-foreground">Continues an earlier run</p>
      {summary.continue_note !== null ? (
        <p className="text-xs wrap-anywhere whitespace-pre-wrap text-muted-foreground">
          {summary.continue_note}
        </p>
      ) : null}
    </>
  )
}

function Band({
  children,
  ruled = true,
}: {
  children: ReactNode
  ruled?: boolean
}) {
  return (
    <div
      className={cn("-mx-4 flex flex-col gap-3 px-4", ruled && "border-t pt-3")}
    >
      {children}
    </div>
  )
}

function lastLine(text: string | null | undefined): string | null {
  const line = text
    ?.split("\n")
    .map((item) => item.trim())
    .filter((item) => item !== "")
    .at(-1)
  return line === undefined || line === "" ? null : line
}

function stepEnd(steps: readonly Step[], startedAt: string | null) {
  const last = steps.at(-1)
  if (last === undefined) return startedAt
  const at = Date.parse(last.at)
  return Number.isNaN(at)
    ? startedAt
    : new Date(at + last.duration_ms).toISOString()
}

function RunMenu({
  requestId,
  onEdit,
}: {
  requestId: string
  onEdit: (() => void) | null
}) {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        render={
          <Button
            type="button"
            size="icon-sm"
            aria-label="Run actions"
            className="text-muted-foreground hover:text-foreground"
          />
        }
      >
        <EllipsisIcon aria-hidden="true" />
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-[200px]">
        {onEdit === null ? null : (
          <DropdownMenuItem onClick={onEdit}>
            <PencilIcon aria-hidden="true" />
            Edit the request
          </DropdownMenuItem>
        )}
        <DropdownMenuItem
          onClick={() => {
            navigator.clipboard.writeText(requestId).then(
              () => toast.success("Request ID copied."),
              () =>
                toast.error(
                  "Could not copy. Select the text and press Ctrl+C or Cmd+C."
                )
            )
          }}
        >
          <CopyIcon aria-hidden="true" />
          Copy request ID
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}

function answerNoteText(pieces: number): string {
  return `The answer is written once the steps finish, so every claim can point at evidence. ${pieces} ${pieces === 1 ? "piece" : "pieces"} so far.`
}

export function RequestTurn({
  summary,
  dashboardTitle,
  loadSteps,
  onRetried,
  buildOnScreen = false,
  latest = true,
  answerActions,
  about = null,
  edit,
}: Props) {
  const { principal } = useRouteContext({ from: "/_authed" })
  const narrow = useNarrow()
  const [detailsOpen, setDetailsOpen] = useState(false)
  const [editing, setEditing] = useState(false)
  const query = useQuery({
    ...observebaseRequestQuery(summary.id),
    enabled:
      isActive(summary.status) ||
      loadSteps ||
      detailsOpen ||
      mayHaveFinding(summary),
  })
  const live = query.data
  useRunEvents(live)
  const settled = !isActive(summary.status)
  const showLive = live !== undefined && !(settled && !isTerminal(live))
  const request: TurnSummary = showLive ? live : summary
  const readsData = request.kind === "investigate"
  const words = runWords(request)
  const investigates = request.investigation
  const detail = showLive ? live : undefined
  const build = request.build
  const answers = mayHaveFinding(request)
  const answerElementId = `answer-${summary.id}`
  const answerTarget: AnswerTarget | undefined =
    !answers || request.status !== "succeeded" || detail?.finding == null
      ? undefined
      : {
          observationId: detail.finding.observation_id,
          elementId: answerElementId,
        }
  const openNewRun = useOpenNewRun(request, onRetried, "build")
  const own = request.requested_by.id === principal.id
  const mayReadBuild = own || live?.read_only === true
  const active = isActive(request.status)
  const stalled = active && stopsPolling(query.error)
  const pollFailures = usePollFailures(summary.id)
  const reconnecting =
    active && !stalled && pollFailures >= reconnectingAfterFailures
  const steps = detail?.steps ?? []
  const planChange = planChangeText(steps)
  const savedBuild = request.result_kind === "partial_version"
  useSettledRefresh({
    active,
    status: request.status,
    dashboardId: request.dashboard_id,
  })

  const elapsed = useElapsed(active ? request.started_at : null)
  const kind = runKindOf(request)
  const record =
    kind === "Investigate" ||
    (kind === "Ask" &&
      (active ||
        request.result_kind === "answer" ||
        request.result_kind === "observation"))
  const finding = detail?.finding ?? null
  const state = runStateOf(detail ?? request, kind, finding)
  const partial = request.status === "succeeded" && isPartialAnswer(finding)
  const usage = detail?.usage ?? null
  const tracksStages = readsData && usage?.stage !== undefined
  const editable =
    edit !== undefined && !active && words !== null && own ? edit : undefined
  const stepRange = {
    from: detail?.from ?? null,
    to: detail?.to ?? null,
  }
  const notChecked = finding?.not_checked ?? []
  const askAdmin = useAskAdmin(notChecked)
  const evidenceTitles = useMemo(
    () =>
      new Map(
        finding === null
          ? []
          : evidenceItems(finding).map((item) => [item.id, item.title])
      ),
    [finding]
  )
  const rerun: StepRerun | null =
    !active && detail !== undefined
      ? { request: detail, onRerun: (next) => void openNewRun(next) }
      : null
  const meta = runMetaText({
    steps:
      detail === undefined || request.status === "queued"
        ? null
        : detail.steps.length,
    running: request.status === "running",
    took: active
      ? elapsed === null
        ? undefined
        : formatRunDuration(elapsed)
      : tookText(request.started_at, request.finished_at),
    cost: narrow || kind === "Build" ? undefined : costText(usage?.cost_usd),
    window:
      narrow || detail === undefined || kind === "Revise"
        ? null
        : windowText(detail),
  })
  const hypotheses = usage?.hypotheses ?? []
  const tally = stepTally(
    steps,
    request.status === "running",
    hypothesisLabel(hypotheses, usage?.focus)
  )
  const queuedText =
    (detail === undefined ? null : waitingText(detail)) ??
    (detail !== undefined &&
    (detail.queue_position !== null || detail.state === "canceling")
      ? buildStatusText({
          status: detail.status,
          build: null,
          failureCode: detail.failure_code,
          queuePosition: detail.queue_position,
          canceling: detail.state === "canceling",
        })
      : null)
  const currentText =
    queuedText ??
    lastLine(detail?.live_text) ??
    (readsData ? "Investigating" : "Working")
  const shownProblems =
    !active && request.status === "succeeded" && !detailsOpen
      ? problemSteps(steps, partial)
      : []
  const folded = useFoldsIntoNewer(summary.id, detail?.versions)
  const versions = useVersionsView(
    !active && detail?.versions?.at(-1)?.id === detail?.id
      ? (detail ?? null)
      : null
  )
  const showsAnswer =
    answers &&
    request.status === "succeeded" &&
    (versions === null || versions.view === versions.request.id)
  const answerOffersRerun =
    showsAnswer && detail?.finding != null && !investigates
  const controls =
    detail !== undefined &&
    (detail.can_cancel ||
      detail.allowed_actions.includes("conclude") ||
      detail.conclude_requested_at !== null)
      ? detail
      : null

  if (folded) return null

  return (
    <section
      data-request={summary.id}
      aria-label={`Request ${shortRequestId(summary.id)}`}
      aria-busy={active}
      className={cn(
        "flex scroll-mt-4 flex-col gap-3 rounded-card border px-4 py-3.5",
        active && record && !narrow && "border-primary"
      )}
    >
      <div className="flex items-start gap-2">
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          <RunKindChip kind={kind} />
          {shownState(kind, state) ? (
            <RunStateChip state={state} proposalId={request.proposal_id} />
          ) : null}
          {versions === null ? null : <VersionTabs versions={versions} />}
        </div>
        <div className="ml-auto flex flex-none items-center gap-1">
          {active && controls !== null ? (
            <>
              {controls.state === "running" ? (
                <ConcludeButton request={controls} />
              ) : null}
              {narrow ? null : <RunStopButton request={controls} />}
            </>
          ) : null}
          {!active && record && (detail === undefined || steps.length > 0) ? (
            <Button
              type="button"
              variant="ghost"
              size="sm"
              aria-expanded={detailsOpen}
              onClick={() => setDetailsOpen((open) => !open)}
            >
              <ChevronDownIcon
                aria-hidden="true"
                className={cn(detailsOpen && "rotate-180")}
              />
              Steps
            </Button>
          ) : null}
          {!active && (record || editable !== undefined) ? (
            <RunMenu
              requestId={summary.id}
              onEdit={
                editable !== undefined &&
                (kind !== "Revise" || request.status !== "succeeded") &&
                !editable.disabled
                  ? () => setEditing(true)
                  : null
              }
            />
          ) : null}
        </div>
      </div>
      <div className="flex flex-col gap-1.5">
        {editing && editable !== undefined && words !== null ? (
          <EditRequestForm
            run={{ kind, dashboardId: request.dashboard_id }}
            prompt={words}
            edit={editable}
            onDone={() => setEditing(false)}
          />
        ) : (
          <RunTitle prompt={words} />
        )}
        <RunContext refs={request.context ?? []} />
        <RunByline
          requester={request.requested_by}
          meta={meta}
          avatar={!narrow}
        />
        <Sender summary={request} />
        <ContinuedFrom summary={request} />
      </div>
      {tracksStages ? (
        <div className="flex flex-col gap-3">
          <StageTrack stage={usage.stage} finished={!active} />
          {active ? (
            <BudgetTrack usage={usage} steps={steps} growth={!narrow} />
          ) : null}
        </div>
      ) : null}
      {active && record ? (
        <>
          <Band ruled={!narrow}>
            {request.status === "running" ? (
              <StepTicks tally={tally} withText={!narrow} />
            ) : null}
            <CurrentStep
              text={currentText}
              since={
                request.status === "running"
                  ? stepEnd(steps, request.started_at)
                  : null
              }
            />
            {reconnecting ? (
              <p className="text-13 text-muted-foreground">Reconnecting...</p>
            ) : null}
            {stalled ? (
              <Stalled
                message={query.error?.message ?? ""}
                retrying={query.isFetching}
                onRetry={() => void query.refetch()}
              />
            ) : null}
            {narrow ? (
              <RailButtons
                runId={summary.id}
                ledger={
                  readsData && hypotheses.length > 0 ? hypotheses.length : null
                }
                evidence={finding?.evidence.length ?? evidenceSoFar(steps)}
              />
            ) : null}
          </Band>
          {narrow ? null : readsData ? (
            <>
              {leadingHypothesis(usage) === null ? null : (
                <Band>
                  <LeadingHypothesisBlock runId={summary.id} usage={usage} />
                </Band>
              )}
              {steps.length === 0 ? null : (
                <Band>
                  <StepRows
                    steps={steps}
                    requestId={summary.id}
                    range={stepRange}
                    heading="Last steps"
                    latest={4}
                  />
                </Band>
              )}
            </>
          ) : (
            <>
              {steps.length === 0 ? null : (
                <Band>
                  <StepRows
                    steps={steps}
                    requestId={summary.id}
                    range={stepRange}
                  />
                </Band>
              )}
              <Band>
                <p className="flex items-start gap-2 text-13 text-muted-foreground">
                  <ClockIcon
                    aria-hidden="true"
                    className="mt-0.5 size-3.5 flex-none"
                  />
                  {answerNoteText(evidenceSoFar(steps))}
                </p>
              </Band>
            </>
          )}
        </>
      ) : null}
      {!active && record && detailsOpen ? (
        <Band>
          {detail !== undefined ? (
            <StepRows
              steps={steps}
              requestId={summary.id}
              range={stepRange}
              notChecked={notChecked}
              evidenceTitles={evidenceTitles}
              rerun={rerun}
              askAdmin={askAdmin}
            />
          ) : query.isError ? (
            <div className="flex flex-wrap items-center gap-3 text-13 text-muted-foreground">
              <span>{couldNotLoad("the steps")}.</span>
              <RetryButton
                busy={query.isFetching}
                onClick={() => void query.refetch()}
              >
                Retry
              </RetryButton>
            </div>
          ) : (
            <p className="text-13 text-muted-foreground">Loading steps...</p>
          )}
        </Band>
      ) : null}
      {shownProblems.length > 0 ? (
        <StepRows
          steps={shownProblems}
          requestId={summary.id}
          range={stepRange}
          notChecked={notChecked}
          evidenceTitles={evidenceTitles}
          rerun={rerun}
          askAdmin={askAdmin}
        />
      ) : null}
      {active && !record ? (
        <div className="flex flex-col gap-2.5">
          {build !== null && !readsData ? (
            <BuildCard
              request={detail ?? request}
              build={build}
              mayReadBuild={mayReadBuild}
              onContinued={(next) => void openNewRun(next)}
              compact={buildOnScreen}
            />
          ) : (
            <span className="flex items-center gap-2 text-13">
              <StatusIcon tone="running" />
              {queuedText ?? workingText(request, dashboardTitle)}
            </span>
          )}
          <StepTimeline
            steps={steps}
            working={showsWorkingRow(request, stalled)}
            reconnecting={reconnecting}
            liveText={detail?.live_text}
            requestId={summary.id}
            pane
            withMessages={words !== null}
            answer={answerTarget}
          />
          {stalled ? (
            <Stalled
              message={query.error?.message ?? ""}
              retrying={query.isFetching}
              onRetry={() => void query.refetch()}
            />
          ) : null}
        </div>
      ) : null}
      {!active && !record ? (
        <details onToggle={(event) => setDetailsOpen(event.currentTarget.open)}>
          <summary className="cursor-pointer text-13 text-muted-foreground">
            {detail === undefined
              ? "Show steps"
              : stepSummary(
                  detail.steps,
                  tookText(request.started_at, request.finished_at),
                  costText(detail.usage?.cost_usd)
                )}
          </summary>
          <div className="flex flex-col gap-2.5 pt-2.5 pl-0.5">
            {detail !== undefined ? (
              <StepTimeline
                steps={steps}
                working={false}
                reconnecting={false}
                requestId={summary.id}
                pane
                withMessages={words !== null}
                answer={answerTarget}
              />
            ) : query.isError ? (
              <div className="flex flex-wrap items-center gap-3 text-13 text-muted-foreground">
                <span>{couldNotLoad("the steps")}.</span>
                <RetryButton
                  busy={query.isFetching}
                  onClick={() => void query.refetch()}
                >
                  Retry
                </RetryButton>
              </div>
            ) : (
              <p className="text-13 text-muted-foreground">Loading steps...</p>
            )}
          </div>
        </details>
      ) : null}
      {!active && planChange !== null ? (
        <p className="text-13 text-muted-foreground">{planChange}</p>
      ) : null}
      {savedBuild ? (
        <p className="text-13">
          {own ? "You" : request.requested_by.name} saved what was built as
          version {request.result_version}.
        </p>
      ) : null}
      {showsAnswer ? (
        detail?.finding != null ? (
          <RunEvidence requestId={summary.id} finding={detail.finding}>
            <div
              id={answerElementId}
              tabIndex={-1}
              className="flex scroll-mt-4 flex-col gap-3 outline-none"
            >
              {!investigates ? (
                <ChatAnswer
                  request={detail}
                  finding={detail.finding}
                  own={own}
                  about={about}
                  onRevised={openNewRun}
                  actions={answerActions}
                />
              ) : (
                <SavedAnswerCard
                  finding={detail.finding}
                  showOpenLink
                  chatId={detail.chat_id ?? undefined}
                  actions={answerActions}
                  canSave={own}
                />
              )}
              {(detail.finding.existing?.length ?? 0) > 0 ? (
                <ExistingMatches
                  matches={detail.finding.existing ?? []}
                  prompt={own && request.dashboard_id === null ? words : null}
                  request={detail}
                />
              ) : null}
              {detail.finding.ask_on !== null && words !== null ? (
                <AskOnDashboard askOn={detail.finding.ask_on} prompt={words} />
              ) : null}
            </div>
          </RunEvidence>
        ) : detail !== undefined &&
          (request.result_kind === "none" || !query.isFetching) ? (
          <p className="text-13 text-muted-foreground">
            {noFindingText(detail)}
          </p>
        ) : null
      ) : null}
      {versions === null ? null : <VersionsStrip versions={versions} />}
      {!active && detail !== undefined && !answerOffersRerun ? (
        <RerunControl
          request={detail}
          admin={roleAtLeast(principal.role, "admin")}
          onRerun={(next) => void openNewRun(next)}
        />
      ) : null}
      {!answers &&
      (request.status === "succeeded" || savedBuild) &&
      request.result_version !== null &&
      request.dashboard_id !== null ? (
        <ResultCard
          dashboardId={request.dashboard_id}
          version={request.result_version}
          finishedAt={resultFinishedAt(request)}
          eager={loadSteps}
          partial={savedBuild && words !== null ? { prompt: words } : undefined}
          addMissing={latest}
        />
      ) : null}
      {request.proposal_id != null &&
      (request.status === "succeeded" || live?.settled === "proposed") ? (
        <RunProposal
          proposalId={request.proposal_id}
          dashboardTitle={dashboardTitle}
        />
      ) : null}
      <DraftOutcomeView run={request} mayAct={own} />
      {request.status === "failed" && !savedBuild ? (
        <TurnFailure
          request={request}
          onRetried={onRetried}
          opensRunsIn="build"
        />
      ) : null}
      {request.status === "failed" && !savedBuild && build !== null ? (
        <BuildCard
          request={request}
          build={build}
          mayReadBuild={mayReadBuild}
          onContinued={(next) => void openNewRun(next)}
          compact={buildOnScreen}
        />
      ) : null}
    </section>
  )
}
