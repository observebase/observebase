import {
  useCallback,
  useEffect,
  useId,
  useRef,
  useState,
  type RefObject,
} from "react"
import { useQueries, useQuery } from "@tanstack/react-query"
import { useRouteContext, useSearch } from "@tanstack/react-router"
import { LockIcon, XIcon } from "lucide-react"

import { useActivityStore, useCurrentChat } from "@/activity/activity-store"
import { keepFocusThroughPaneSwitch } from "@/components/dock/dock-focus"
import { useChatScroll } from "@/chat/chat-scroll"
import { useAllChatTurns, useChat } from "@/chat/chats-queries"
import { useLatestDashboardChat } from "@/chat/dashboard-chat"
import { OwnMessage } from "@/chat/own-message"
import { ChatAnswer } from "@/chat/request-turn"
import { TurnFailure } from "@/chat/turn-failure"
import { noFindingText } from "@/chat/turn-model"
import { AuthorMark } from "@/components/author-mark"
import { observebaseAgentMark } from "@/lib/author"
import { StatusIcon } from "@/components/status-label"
import { Button } from "@/components/ui/button"
import { Composer } from "@/conversation/composer"
import type { GateInput } from "@/conversation/delivery"
import { arrivingClass } from "@/components/motion"
import { useComposer, type ComposerModel } from "@/conversation/use-composer"
import { useCanvasTool, useReportSending } from "@/dashboards/canvas-tools"
import type { SidePanelCard } from "@/dashboards/dock"
import {
  useSetDashboardSearch,
  validateDashboardSearch,
} from "@/dashboards/search"
import { couldNotLoad, noModelText } from "@/lib/copy"
import { cn } from "@/lib/utils"
import {
  isTerminal,
  observebaseRequestQuery,
  type ObservebaseRequest,
} from "@/observebase/queries"
import { runningOwnTurnId } from "@/observebase/conversation"
import type { Anchor, Point } from "@/panels/anchors"

import { MessageBody, noMentions } from "./message-body"
import {
  askChips,
  askWorkingText,
  pinName,
  spotLabel,
  spotTurnIds,
} from "./ask-spot"
import { CanvasPopover, keepsTyping, panelTitleOf } from "./canvas-composer"
import { useBoxSized } from "./canvas-box-grip"
import {
  isAbout,
  ownerOf,
  spotTarget,
  usePanelZone,
  type CanvasSubject,
} from "./canvas-host"

type AskSpot = {
  ownerId: string
  anchor: Anchor | null
  at: Point | null
  surface: string | null
}

type AskedTurn = { requestId: string; chatId: string }

export const privateText = "Only you and Superusers can see this."
const reviseDraftText =
  "A change you ask for is kept as your unsaved draft until you save it; a saved version is visible to everyone who can see the dashboard."
export const noModelAskText = `${noModelText}, so the agent cannot answer.`

type Props = {
  subject: CanvasSubject
  panelTitle: string
  surfaceRef: RefObject<HTMLElement | null>
  gate: GateInput
  spot: AskSpot
  turn: AskedTurn | null
  openChatId: string | null
  onChatAsked: (chatId: string) => void
}

const newChat = "new"

export function openChatOf(chat: string | undefined): string | null {
  return chat === undefined || chat === newChat ? null : chat
}

type OpenChat = {
  read_only: boolean
  dashboard_id: string | null
  observation_id: string | null
}

function useContinuedChat(
  openChatId: string | null,
  subject: CanvasSubject
): string | null {
  const open = useChat(openChatId ?? undefined).data?.chat
  return continuedChat(openChatId, open, subject)
}

function continuedChat(
  openChatId: string | null,
  open: OpenChat | undefined,
  subject: CanvasSubject
): string | null {
  if (openChatId === null || open === undefined) return null
  return !open.read_only && isAbout(open, subject) ? openChatId : null
}

export type ChatWrite = "switch" | "show" | null

export function chatWriteOf(
  pane: SidePanelCard | null,
  chatId: string,
  addressChat: string | undefined
): ChatWrite {
  if (pane === "activity" || pane === "discussion") return "switch"
  if (pane === "chat" && chatId !== addressChat) return "show"
  return null
}

export function useOpenChat(dashboardId: string, pane: SidePanelCard | null) {
  const addressChat = useSearch({
    strict: false,
    select: (search: Record<string, unknown>) =>
      validateDashboardSearch(search).chat,
  })
  const rememberChat = useActivityStore((state) => state.setChat)
  useEffect(() => {
    if (addressChat !== undefined && addressChat !== newChat) {
      rememberChat(dashboardId, addressChat)
    }
  }, [addressChat, dashboardId, rememberChat])
  const chat = useCurrentChat(
    dashboardId,
    pane === "chat" ? addressChat : undefined
  )
  const latest = useLatestDashboardChat(dashboardId)
  const setSearch = useSetDashboardSearch()
  const select = useCallback(
    (chatId: string) => {
      rememberChat(dashboardId, chatId)
      const write = chatWriteOf(pane, chatId, addressChat)
      if (write === null) return
      if (write === "switch") keepFocusThroughPaneSwitch()
      setSearch((state) => ({ ...state, tab: "chat", chat: chatId }), {
        replace: true,
      })
    },
    [rememberChat, dashboardId, pane, addressChat, setSearch]
  )
  return {
    chatId: addressChat === newChat ? null : openChatOf(chat ?? latest),
    select,
  }
}

function useReturnFocus(surfaceRef: RefObject<HTMLElement | null>) {
  const [origin] = useState(() => {
    const active = document.activeElement
    return active instanceof HTMLElement &&
      active.closest('[role="toolbar"]') === null
      ? active
      : null
  })
  const target = useCallback(
    () =>
      origin !== null && origin.isConnected
        ? origin
        : panelTitleOf(surfaceRef.current),
    [origin, surfaceRef]
  )
  useEffect(
    () => () => {
      if (focusDropped()) target()?.focus()
    },
    [target]
  )
  return () => target() ?? true
}

function focusDropped(): boolean {
  const active = document.activeElement
  return active === null || active === document.body
}

function closeAsk() {
  useCanvasTool.getState().leave("close")
}

function leaveAsk(reason: string) {
  const store = useCanvasTool.getState()
  if (keepsTyping(reason, store.text)) return
  store.leave("close")
}

function useAskText() {
  const value = useCanvasTool((state) => state.text)
  const onChange = useCanvasTool((state) => state.setText)
  return { value, onChange }
}

function disabledReasonOf(model: ComposerModel): string | null {
  return model.gate.kind === "no-model" ? noModelAskText : null
}

function PrivateFooter() {
  return (
    <p className="flex items-center gap-1.5 border-t px-3 py-2 text-xs text-muted-foreground">
      <LockIcon aria-hidden="true" className="size-3.5" />
      {privateText}
    </p>
  )
}

function AskDraft({
  subject,
  panelTitle,
  gate,
  spot,
  openChatId,
  onChatAsked,
}: Omit<Props, "turn" | "surfaceRef">) {
  const zone = usePanelZone()
  const [ownDraft] = useState(() => useCanvasTool.getState().draft)
  const chatId = useContinuedChat(openChatId, subject)
  const model = useComposer({
    draft: useAskText(),
    subject,
    place: { kind: "canvas", tool: "ask", chatId },
    target: spotTarget(subject, spot.ownerId, spot.anchor),
    gate,
    onSent: (sent) => {
      if (sent.via !== "chat") return
      if (useCanvasTool.getState().draft !== ownDraft) return
      const asked = sent.request.chat_id ?? sent.request.id
      onChatAsked(asked)
      useCanvasTool.getState().showTurn({
        requestId: sent.request.id,
        chatId: asked,
        ...spot,
      })
    },
  })
  useReportSending(model.pending)
  const sized = useBoxSized()
  return (
    <div className={cn("p-2", sized && "flex min-h-0 flex-auto flex-col")}>
      <Composer
        model={model}
        size="line"
        fill={sized}
        label="Ask about this"
        formLabel="Ask on the canvas"
        placeholder="Ask about this"
        disabledReason={disabledReasonOf(model)}
        contextChips={askChips(panelTitle, spot.anchor, zone)}
      />
    </div>
  )
}

function AgentPart({
  request,
  subject,
  arrived,
  onAsked,
}: {
  request: ObservebaseRequest
  subject: CanvasSubject
  arrived: boolean
  onAsked: (request: ObservebaseRequest) => void
}) {
  const { principal } = useRouteContext({ from: "/_authed" })
  if (request.status === "queued" || request.status === "running") {
    return (
      <p
        role="status"
        className="flex items-center gap-2 text-13 text-muted-foreground"
      >
        <StatusIcon tone="running" />
        {askWorkingText(request)}
      </p>
    )
  }
  if (request.status === "failed") {
    return <TurnFailure request={request} onRetried={onAsked} />
  }
  if (request.finding == null) {
    return (
      <p className="text-13 text-muted-foreground">{noFindingText(request)}</p>
    )
  }
  return (
    <div className={cn(arrived && arrivingClass)}>
      <ChatAnswer
        request={request}
        finding={request.finding}
        own={request.requested_by.id === principal.id}
        about={subject}
        onRevised={(next) => {
          onAsked(next)
          return Promise.resolve()
        }}
        reviseNote={reviseDraftText}
      />
    </div>
  )
}

function AskTurn({
  requestId,
  subject,
  onAsked,
}: {
  requestId: string
  subject: CanvasSubject
  onAsked: (request: ObservebaseRequest) => void
}) {
  const { principal } = useRouteContext({ from: "/_authed" })
  const query = useQuery(observebaseRequestQuery(requestId))
  const [settledAtFirst] = useState(() => isTerminal(query.data))
  const request = query.data
  if (request === undefined) {
    return (
      <li className="text-13 text-muted-foreground" data-request={requestId}>
        {query.isError ? `${couldNotLoad("this question")}.` : "Loading"}
      </li>
    )
  }
  const prompt = (
    <div className="text-13">
      <MessageBody body={request.prompt} mentions={noMentions} markdown />
    </div>
  )
  return (
    <li className="flex flex-col gap-2.5" data-request={requestId}>
      {request.requested_by.id === principal.id ? (
        <OwnMessage createdAt={request.created_at}>{prompt}</OwnMessage>
      ) : (
        <div className="flex flex-col gap-1">
          <span className="text-xs font-medium">
            {request.requested_by.name}
          </span>
          {prompt}
        </div>
      )}
      <div className="flex gap-2.5">
        <AuthorMark mark={observebaseAgentMark} />
        <div className="flex min-w-0 flex-1 flex-col gap-2">
          <AgentPart
            request={request}
            subject={subject}
            arrived={!settledAtFirst}
            onAsked={onAsked}
          />
        </div>
      </div>
    </li>
  )
}

function AskThread({
  subject,
  panelTitle,
  gate,
  spot,
  turn,
}: Omit<Props, "openChatId" | "onChatAsked" | "surfaceRef"> & {
  turn: AskedTurn
}) {
  const zone = usePanelZone()
  const { chat, turns, ready } = useAllChatTurns(turn.chatId)
  const [askedHere, setAskedHere] = useState<string[]>([])
  const placed = turns.map((each) => ({
    ...each,
    panel_id: ownerOf(subject, each),
  }))
  const ids = spotTurnIds(
    placed,
    { requestId: turn.requestId, panelId: spot.ownerId, anchor: spot.anchor },
    askedHere
  )
  function asked(request: ObservebaseRequest) {
    setAskedHere((current) =>
      current.includes(request.id) ? current : [...current, request.id]
    )
  }
  const { principal } = useRouteContext({ from: "/_authed" })
  const requests = useQueries({
    queries: ids.map((id) => observebaseRequestQuery(id)),
  })
  const runningRequestId = runningOwnTurnId(
    requests.map((request) => request.data),
    principal.id
  )
  const list = useRef<HTMLOListElement>(null)
  const [initialTarget, setInitialTarget] = useState<string | null>(null)
  if ((ready || chat.isError) && initialTarget === null) {
    setInitialTarget(ids.at(-1) === turn.requestId ? "" : turn.requestId)
  }
  const { pinToEnd } = useChatScroll(list, initialTarget)
  const model = useComposer({
    draft: useAskText(),
    subject,
    place: { kind: "canvas", tool: "ask", chatId: turn.chatId },
    target: spotTarget(subject, spot.ownerId, spot.anchor),
    gate,
    runningRequestId,
    onSent: (sent) => {
      if (sent.via !== "chat") return
      pinToEnd()
      asked(sent.request)
    },
  })
  useReportSending(model.pending)
  const field = model.field
  useEffect(() => {
    if (focusDropped()) field.current?.focus()
  }, [field])
  const sized = useBoxSized()
  return (
    <>
      <div className="flex items-center gap-0.5 border-b py-1.5 pr-1.5 pl-3">
        <span className="min-w-0 flex-1 truncate text-xs text-muted-foreground">
          {spotLabel(panelTitle, spot.anchor, zone)}
        </span>
        <Button
          type="button"
          size="icon-sm"
          aria-label="Close"
          onClick={closeAsk}
        >
          <XIcon aria-hidden="true" />
        </Button>
      </div>
      <div
        className={cn(
          "flex min-h-0 [scrollbar-width:thin] [scrollbar-color:var(--muted-foreground)_transparent] flex-col overflow-y-auto",
          sized ? "flex-auto" : "max-h-[min(28rem,60vh)]"
        )}
      >
        <ol
          ref={list}
          aria-label="Your chat on this spot"
          className="flex flex-col gap-3.5 p-3"
        >
          {ids.map((id) => (
            <AskTurn
              key={id}
              requestId={id}
              subject={subject}
              onAsked={asked}
            />
          ))}
        </ol>
      </div>
      <div className="px-3 pb-2.5">
        <Composer
          model={model}
          size="line"
          label="Ask a follow-up"
          formLabel="Ask a follow-up"
          placeholder="Ask a follow-up"
          disabledReason={disabledReasonOf(model)}
        />
      </div>
    </>
  )
}

export function AskPopover(props: Props) {
  const finalFocus = useReturnFocus(props.surfaceRef)
  const popupId = useId()
  const { turn, spot, panelTitle } = props
  const zone = usePanelZone()
  return (
    <CanvasPopover
      box="ask"
      id={popupId}
      surfaceRef={props.surfaceRef}
      at={spot.at}
      label={
        turn === null
          ? `Ask about ${spotLabel(panelTitle, spot.anchor, zone)}`
          : pinName(panelTitle, spot.anchor, zone)
      }
      initialFocus={() =>
        document.getElementById(popupId)?.querySelector("textarea") ?? true
      }
      finalFocus={finalFocus}
      className="flex flex-col border-primary"
      onClose={leaveAsk}
    >
      {turn === null ? (
        <AskDraft {...props} />
      ) : (
        <AskThread {...props} turn={turn} />
      )}
      <PrivateFooter />
    </CanvasPopover>
  )
}
