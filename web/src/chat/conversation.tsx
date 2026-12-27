import { useQuery, useQueryClient } from "@tanstack/react-query"
import { Link, useRouteContext } from "@tanstack/react-router"
import {
  useImperativeHandle,
  useMemo,
  useRef,
  useState,
  type RefObject,
} from "react"

import { ApiError, sentence } from "@/api/errors"
import { ScrollPane } from "@/components/scroll-pane"
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert"
import { Skeleton } from "@/components/ui/skeleton"
import { latestDashboardQuery } from "@/dashboards/queries"
import { couldNotLoad } from "@/lib/copy"
import { chatLink, runLink } from "@/lib/links"
import { agentZone } from "@/lib/preferences"
import { useNarrow } from "@/lib/use-narrow"
import {
  holdsChat,
  orderTurns,
  runningOwnTurnId,
} from "@/observebase/conversation"
import {
  useAgentInfo,
  useObservebaseRequest,
  type ObservebaseRequest,
} from "@/observebase/queries"
import { requestOrigin } from "@/observebase/request-origin"
import { useRevisions } from "@/revisions/queries"

import { Composer } from "@/conversation/composer"
import { followUpPlaceholder } from "@/conversation/composer-run"
import { ungated } from "@/conversation/delivery"
import type { Opens, Subject } from "@/conversation/send-plan"
import { useComposer } from "@/conversation/use-composer"

import { ExampleChips } from "./example-chips"

import { draftOf } from "@/scope/scope"
import { EvidenceRail } from "@/runs/evidence-rail"

import { AskAgainButton, useAskInChat } from "./ask-again"
import { useAllChatTurns, type Chat } from "./chats-queries"
import { collapsesTurn } from "./collapsed-model"
import { CollapsedRun } from "./collapsed-run"
import { useOpenSent } from "./open-sent"
import { useChatScroll } from "./chat-scroll"
import { QueuedTurnRow } from "./queued-row"
import type { QueuedTurn } from "./queued-turn"
import { RequestNotFound } from "./request-not-found"
import { RequestTurn, type TurnSummary } from "./request-turn"
import { offersFollowUps } from "./turn-model"
import { RetryButton } from "./turn-failure"
import {
  runChips,
  type AskedRun,
  panelChips,
  panelTarget,
  useFocusOnPanel,
  usePanelThings,
  type ChatPanel,
} from "./panel-target"

const stepsLoadedTurns = 3
const answerPlaceholder = "Choose above, or type your answer"
export const dashboardAsk = "Ask about this dashboard"

function isActiveStatus(status: TurnSummary["status"]): boolean {
  return status === "queued" || status === "running"
}

function TurnSkeleton() {
  return (
    <div aria-busy="true" className="flex flex-col gap-[18px]">
      <Skeleton className="h-11 w-2/3 self-end rounded-xl" />
      <div className="flex gap-3">
        <Skeleton className="size-[26px] flex-none rounded-tile" />
        <Skeleton className="h-[172px] flex-1 rounded-card" />
      </div>
    </div>
  )
}

function ConversationSkeleton() {
  return (
    <div className="mx-auto w-full max-w-[820px] pt-2">
      <TurnSkeleton />
    </div>
  )
}

function LoadError({
  message,
  busy,
  onRetry,
}: {
  message: string
  busy: boolean
  onRetry: () => void
}) {
  return (
    <div className="mx-auto w-full max-w-[820px]">
      <Alert variant="destructive">
        <AlertTitle>{couldNotLoad("this request")}</AlertTitle>
        <AlertDescription>
          <p>{sentence(message)}</p>
          <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
            <RetryButton busy={busy} onClick={onRetry}>
              Retry
            </RetryButton>
            <Link to="/ask" className="underline underline-offset-4">
              Back to Observebase
            </Link>
          </div>
        </AlertDescription>
      </Alert>
    </div>
  )
}

type Turn = { id: string; summary: TurnSummary }

const openChatClass =
  "rounded-sm text-xs text-muted-foreground underline outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"

function PaneHeading({
  requestId,
  chatId,
}: {
  requestId: string
  chatId: string | null
}) {
  return (
    <div className="flex w-full items-center justify-between gap-2 pb-2">
      <h2 className="text-sm font-semibold">Chat</h2>
      {chatId === null ? (
        <Link {...runLink(requestId)} className={openChatClass}>
          Open the chat page
        </Link>
      ) : (
        <Link {...chatLink(chatId)} className={openChatClass}>
          Open the chat page
        </Link>
      )}
    </div>
  )
}

export type ComposerState = {
  active: boolean
  replaying: boolean
  afterFinding: boolean
  scoped: boolean
  queued: boolean
}

export type ReuseText = (text: string) => void

export function ConversationComposer({
  chatId,
  subject,
  dashboardTitle,
  panel,
  run = null,
  askedBy,
  state,
  runningRequestId,
  size = "full",
  reuse,
  autoFocus = false,
  onSent,
}: {
  chatId: string | null
  subject: Subject | null
  dashboardTitle: string | undefined
  panel: ChatPanel | null
  run?: AskedRun | null
  askedBy?: string | undefined
  state: ComposerState
  runningRequestId?: string | undefined
  size?: "full" | "line"
  reuse?: RefObject<ReuseText | null>
  autoFocus?: boolean
  onSent: (request: ObservebaseRequest, opens: Opens) => Promise<void>
}) {
  const narrow = useNarrow()
  const dashboardId = subject?.kind === "dashboard" ? subject.id : null
  const contextChips = [
    ...(dashboardTitle === undefined || dashboardId === null
      ? []
      : [
          {
            id: "dashboard",
            label: `Dashboard: ${dashboardTitle}`,
            covers: { kind: "dashboard" as const, id: dashboardId },
          },
        ]),
    ...panelChips(panel),
    ...runChips(run),
  ]
  const model = useComposer({
    subject,
    place: {
      kind: "chat",
      chatId,
      ...(askedBy === undefined ? {} : { asking: { name: askedBy } }),
    },
    target: panelTarget(panel),
    contextChips,
    gate: ungated,
    runningRequestId,
    queues: state.active,
    onSent: (sent) => {
      run?.onRemove()
      return sent.via === "chat" ? onSent(sent.request, sent.opens) : undefined
    },
  })
  useFocusOnPanel(panel, model.field)
  useFocusOnPanel(run, model.field)
  useImperativeHandle(reuse, () => (text: string) => {
    const typed = model.text.trim()
    model.replaceText(typed === "" ? text : `${typed}\n${text}`)
    requestAnimationFrame(() => {
      const field = model.field.current
      if (field === null) return
      field.focus()
      field.setSelectionRange(field.value.length, field.value.length)
    })
  })
  const things = usePanelThings(dashboardId)
  const about =
    subject?.kind === "dashboard" || subject?.kind === "observation"
      ? subject.kind
      : null
  return (
    <Composer
      model={model}
      size={size}
      rows={2}
      autoFocus={autoFocus}
      queues={state.active && !model.answering}
      contextChips={contextChips}
      things={things}
      placeholder={
        model.answering
          ? answerPlaceholder
          : size === "line"
            ? dashboardAsk
            : followUpPlaceholder({
                active: state.active,
                command: model.command,
                about,
                dashboardTitle,
                replaying: state.replaying,
                afterFinding: state.afterFinding,
                scoped: state.scoped,
                narrow,
                queued: state.queued,
              })
      }
    />
  )
}

type ViewProps = {
  requestId: string
  chatId: string | null
  subject: Subject | null
  dashboardTitle: string | undefined
  turns: Turn[]
  ready: boolean
  historyFailed: boolean
  retryHistory: () => void
  historyBusy: boolean
  readOnly: boolean
  scope: Scope | null | undefined
  queued: QueuedTurn | null
  onSent: (request: ObservebaseRequest) => void
}

type Scope = Chat["scope"]

function ConversationView({
  requestId,
  chatId,
  subject,
  dashboardTitle,
  turns,
  ready,
  historyFailed,
  retryHistory,
  historyBusy,
  readOnly,
  scope,
  queued,
  onSent,
}: ViewProps) {
  const { principal } = useRouteContext({ from: "/_authed" })
  const agent = useAgentInfo()
  const list = useRef<HTMLDivElement>(null)
  const [initialTarget, setInitialTarget] = useState<string | null>(null)
  const [earlierOnLoad, setEarlierOnLoad] = useState<ReadonlySet<string>>(
    () => new Set()
  )
  if (ready && initialTarget === null) {
    setEarlierOnLoad(new Set(turns.slice(0, -1).map((turn) => turn.id)))
    const last = turns.at(-1)
    setInitialTarget(
      last?.id === requestId && isActiveStatus(last.summary.status)
        ? ""
        : requestId
    )
  }
  const { pinToEnd } = useChatScroll(list, initialTarget)

  const active = turns.some((turn) => isActiveStatus(turn.summary.status))
  const runningRequestId = runningOwnTurnId(
    turns.map((turn) => turn.summary),
    principal.id
  )

  function appended(request: ObservebaseRequest) {
    pinToEnd()
    onSent(request)
  }

  const openSent = useOpenSent(appended)

  function focusList() {
    list.current?.focus({ preventScroll: true })
  }

  const followUp = useAskInChat({
    subject,
    chatId: chatId ?? undefined,
    onSent: openSent,
    afterSent: focusList,
  })

  const [expanded, setExpanded] = useState<ReadonlySet<string>>(() => new Set())
  const agentOff = agent.data?.available === false
  const hasDashboard = subject?.kind === "dashboard"
  const latestTurn = turns.at(-1)
  const chatActive = turns.some((turn) => holdsChat(turn.summary))
  const replaying = scope?.as_of != null
  const composerState: ComposerState = {
    active: chatActive,
    replaying,
    afterFinding:
      latestTurn?.summary.kind === "investigate" &&
      latestTurn.summary.status === "succeeded",
    scoped: scope != null,
    queued: queued?.state === "waiting",
  }
  const loadFrom = Math.max(0, turns.length - stepsLoadedTurns)
  const suggestsFollowUps =
    !readOnly &&
    (chatId === null || scope !== undefined) &&
    !agentOff &&
    offersFollowUps({
      turnCount: turns.length,
      latest: latestTurn?.summary,
      viewerId: principal.id,
      aboutDashboard: hasDashboard,
    })

  const transcript = (
    <>
      <PaneHeading requestId={requestId} chatId={chatId} />
      <div
        ref={list}
        role="region"
        aria-label="Conversation"
        tabIndex={-1}
        className="flex w-full flex-1 flex-col gap-[18px] pt-2 pb-6 outline-none"
      >
        {historyFailed ? (
          <div className="flex flex-wrap items-center gap-3 text-13 text-muted-foreground">
            <span>{couldNotLoad("earlier messages")}.</span>
            <RetryButton busy={historyBusy} onClick={retryHistory}>
              Retry
            </RetryButton>
          </div>
        ) : null}
        {initialTarget === null ? (
          <TurnSkeleton />
        ) : (
          turns.map((turn, index) =>
            collapsesTurn(turn.summary, {
              behind: turns.length - 1 - index,
              earlierOnLoad: earlierOnLoad.has(turn.id),
              opened: turn.id === requestId && requestId !== chatId,
              expanded: expanded.has(turn.id),
            }) ? (
              <CollapsedRun
                key={turn.id}
                summary={turn.summary}
                onExpand={() =>
                  setExpanded((current) => new Set(current).add(turn.id))
                }
              />
            ) : (
              <div
                key={turn.id}
                style={
                  index === turns.length - 1
                    ? { viewTransitionName: "chat-prompt" }
                    : undefined
                }
              >
                <RequestTurn
                  summary={turn.summary}
                  dashboardTitle={dashboardTitle}
                  loadSteps={index >= loadFrom || turn.id === requestId}
                  onRetried={appended}
                  buildOnScreen={turn.id === requestId}
                  latest={index === turns.length - 1}
                  about={subject}
                  edit={
                    !readOnly &&
                    chatId !== null &&
                    requestOrigin(turn.summary) === "observebase"
                      ? {
                          chatId,
                          subject,
                          disabled: active,
                          onSent: appended,
                        }
                      : undefined
                  }
                  answerActions={
                    !readOnly &&
                    index === turns.length - 1 &&
                    requestOrigin(turn.summary) === "observebase" &&
                    turn.summary.requested_by.id === principal.id ? (
                      <AskAgainButton
                        prompt={turn.summary.prompt}
                        subject={subject}
                        chatId={chatId ?? undefined}
                        disabled={active}
                        onSent={openSent}
                        afterSent={focusList}
                      />
                    ) : undefined
                  }
                />
              </div>
            )
          )
        )}
        {queued === null || chatId === null || readOnly ? null : (
          <QueuedTurnRow chatId={chatId} queued={queued} />
        )}
      </div>
    </>
  )

  const composerBody = (
    <>
      {suggestsFollowUps ? (
        <div className="pb-2">
          <ExampleChips
            questionsOnly
            label="Suggested follow-ups"
            scope={
              scope === undefined
                ? undefined
                : draftOf(scope, agentZone(undefined))
            }
            disabled={followUp.pending}
            onChoose={(example) => void followUp.ask(example.prompt)}
          />
        </div>
      ) : null}
      <ConversationComposer
        chatId={chatId}
        subject={subject}
        dashboardTitle={dashboardTitle}
        panel={null}
        state={composerState}
        runningRequestId={runningRequestId}
        onSent={openSent}
      />
    </>
  )

  return (
    <EvidenceRail chatId={chatId} turns={turns} enabled={false}>
      <div className="flex min-h-0 flex-1 flex-col items-center">
        <ScrollPane className="flex w-full flex-1 flex-col">
          {transcript}
        </ScrollPane>
        {readOnly ? null : (
          <div
            style={{ viewTransitionName: "chat-composer" }}
            className="w-full flex-none bg-background pt-2 pb-1"
          >
            {composerBody}
          </div>
        )}
      </div>
    </EvidenceRail>
  )
}

export function chatSubject(
  about:
    { dashboard_id: string | null; observation_id: string | null } | undefined
): Subject | null {
  if (about?.dashboard_id != null) {
    return { kind: "dashboard", id: about.dashboard_id }
  }
  if (about?.observation_id != null) {
    return { kind: "observation", id: about.observation_id }
  }
  return null
}

export function Conversation({ requestId }: { requestId: string }) {
  const queryClient = useQueryClient()
  const root = useObservebaseRequest(requestId)
  const [sent, setSent] = useState<ObservebaseRequest[]>([])
  const chatId = root.data?.chat_id ?? undefined
  const readsChat = chatId !== undefined
  const all = useAllChatTurns(chatId)
  const { chat } = all
  const subject = chatSubject(
    readsChat
      ? chat.data?.chat
      : { dashboard_id: root.data?.dashboard_id ?? null, observation_id: null }
  )
  const dashboardId = subject?.kind === "dashboard" ? subject.id : null
  const readOnly = root.data?.read_only === true || root.data?.redacted === true
  const readsDashboard = dashboardId !== null && !readOnly
  const revisions = useRevisions(dashboardId ?? "", {
    enabled: readsDashboard && !readsChat,
  })
  const latest = useQuery({
    ...latestDashboardQuery(queryClient, dashboardId ?? ""),
    enabled: readsDashboard,
  })

  const history = readsChat ? all.turns : revisions.data

  const turns = useMemo<Turn[]>(() => {
    if (root.data === undefined) return []
    const summaries = new Map<string, TurnSummary>()
    for (const request of sent) summaries.set(request.id, request)
    for (const turn of history ?? []) summaries.set(turn.id, turn)
    summaries.set(requestId, root.data)
    const known = [...summaries.values()]
    const ids = orderTurns(requestId, known)
    return ids.flatMap((id) => {
      const summary = summaries.get(id)
      return summary === undefined ? [] : [{ id, summary }]
    })
  }, [root.data, history, sent, requestId])

  if (
    root.error instanceof ApiError &&
    (root.error.status === 404 ||
      (root.data === undefined && root.error.status === 400))
  ) {
    return <RequestNotFound removed={root.data !== undefined} />
  }

  if (root.data === undefined) {
    if (root.isError) {
      return (
        <LoadError
          message={root.error.message}
          busy={root.isFetching}
          onRetry={() => void root.refetch()}
        />
      )
    }
    return <ConversationSkeleton />
  }

  if (readsChat && chat.data === undefined) {
    return chat.isError ? (
      <LoadError
        message={chat.error.message}
        busy={chat.isFetching}
        onRetry={() => void chat.refetch()}
      />
    ) : (
      <ConversationSkeleton />
    )
  }

  return (
    <ConversationView
      requestId={requestId}
      chatId={root.data.chat_id ?? null}
      subject={subject}
      dashboardTitle={latest.data?.dashboard.title}
      turns={turns}
      readOnly={readOnly}
      ready={
        readsChat
          ? all.ready
          : !readsDashboard || revisions.data !== undefined || revisions.isError
      }
      historyFailed={
        readsChat
          ? all.olderFailed
          : revisions.isError && revisions.data === undefined
      }
      retryHistory={() =>
        void (readsChat ? all.older.refetch() : revisions.refetch())
      }
      historyBusy={readsChat ? all.older.isFetching : revisions.isFetching}
      scope={chat.data?.chat.scope}
      queued={chat.data?.chat.queued_turn ?? null}
      onSent={(request) => setSent((previous) => [...previous, request])}
    />
  )
}
