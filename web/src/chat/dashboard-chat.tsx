import { useEffect, useId, useRef, useState, type RefObject } from "react"
import { useQuery, useQueryClient } from "@tanstack/react-query"
import { Link } from "@tanstack/react-router"
import { HistoryIcon, LockIcon, PlusIcon } from "lucide-react"

import { LoadProblem } from "@/components/load-problem"
import { RoleNote } from "@/components/role-note"
import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { ApiError, loadProblemText } from "@/api/errors"
import { Composer } from "@/conversation/composer"
import { ungated } from "@/conversation/delivery"
import { latestDashboardQuery } from "@/dashboards/queries"
import { couldNotLoad } from "@/lib/copy"
import type { FeedKeeper } from "@/lib/feed-place"
import { chatLink } from "@/lib/links"
import type { Place } from "@/conversation/delivery"
import { holdUnsentText } from "@/conversation/unsent-text"
import { placeKey, useComposer } from "@/conversation/use-composer"
import {
  observebaseRequestQuery,
  type ObservebaseRequest,
} from "@/observebase/queries"

import { HistoryList } from "./chat-history"
import {
  aboutLabel,
  chatToAutoOpen,
  newestChat,
  readersLabel,
} from "./chat-rows"
import { useChat, useChats, type Chat } from "./chats-queries"
import { dashboardAsk } from "./conversation"
import { ConversationBody } from "./conversation-body"
import { RequestNotFound } from "./request-not-found"
import { ChatThreadsButton } from "./thread/threads-button"
import {
  panelChips,
  panelTarget,
  useFocusOnPanel,
  usePanelThings,
  type ChatPanel,
} from "./panel-target"

const listedChats = 50
const dashboardThreads = { kind: "dashboard" } as const
const newChatId = "new"
const readOnlyText =
  "You can read your chats about this dashboard. Users who can comment ask here."

export type OpenChat = (chatId: string, options?: { replace?: boolean }) => void

type Props = {
  dashboardId: string
  dashboardTitle: string
  hidden?: boolean
  chatId: string | undefined
  onOpenChat: OpenChat
  panel?: ChatPanel | null
  openThreadId?: string | undefined
  place?: FeedKeeper | undefined
}

function useDashboardChats(dashboardId: string) {
  const { chats, query } = useChats(
    { dashboardId, visibility: "private" },
    listedChats
  )
  return { latestId: newestChat(chats)?.id, query }
}

export function useLatestDashboardChat(
  dashboardId: string
): string | undefined {
  return useDashboardChats(dashboardId).latestId
}

function useHistoryList(chatId: string | undefined, panel: ChatPanel | null) {
  const [listedOver, setListedOver] = useState<string>()
  const shown = `${chatId ?? newChatId}|${panel?.id ?? ""}`
  const listing = listedOver === shown
  return {
    listing,
    toggleList: () => setListedOver(listing ? undefined : shown),
    closeList: () => setListedOver(undefined),
  }
}

export function DashboardChat({
  dashboardId,
  dashboardTitle,
  hidden = false,
  chatId,
  onOpenChat,
  panel = null,
  openThreadId,
  place,
}: Props) {
  const fresh = chatId === newChatId
  const mayAsk = useMayAsk(dashboardId)
  const [draft, setDraft] = useState("")
  const [startedId, setStartedId] = useState<string>()
  const historyButton = useRef<HTMLButtonElement>(null)
  const historyId = useId()
  const drafting = draft.trim() !== ""
  const { latestId, query } = useDashboardChats(dashboardId)
  const openId = fresh ? undefined : (chatId ?? latestId)
  const autoOpenId = chatToAutoOpen(chatId, latestId, drafting)
  useEffect(() => {
    if (autoOpenId !== undefined) onOpenChat(autoOpenId, { replace: true })
  }, [autoOpenId, onOpenChat])
  const { open, turnChatId, missing } = useChatOrTurn(openId)
  useEffect(() => {
    if (turnChatId != null && turnChatId !== openId) {
      onOpenChat(turnChatId, { replace: true })
    }
  }, [openId, turnChatId, onOpenChat])
  const startsChat =
    openId === undefined ||
    (openId === startedId && open.data === undefined && !open.isError)
  useEffect(() => {
    if (startedId === undefined) return
    const place: Place = { kind: "chat", chatId: startedId }
    holdUnsentText(place, placeKey(place), draft)
  }, [startedId, draft])
  function startNew() {
    setDraft("")
    setStartedId(undefined)
    onOpenChat(newChatId)
  }
  const { listing, toggleList, closeList } = useHistoryList(openId, panel)
  const unlisted = query.data === undefined && chatId === undefined

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <ChatBar
        chat={open.data?.chat}
        threadsOf={startsChat ? undefined : openId}
        mayStart={openId !== undefined}
        onNew={() => {
          closeList()
          startNew()
        }}
        historyButton={historyButton}
        history={{
          panelId: historyId,
          open: listing,
          any: latestId !== undefined,
          onToggle: toggleList,
        }}
      />
      {listing ? (
        <DashboardHistory
          id={historyId}
          dashboardId={dashboardId}
          currentChatId={openId}
          button={historyButton}
          onOpenChat={(id) => {
            closeList()
            onOpenChat(id)
          }}
          onLeaveChat={startNew}
        />
      ) : null}
      <div hidden={listing} className="flex min-h-0 flex-1 flex-col px-4 pt-3">
        {unlisted ? (
          <UnlistedChats query={query} />
        ) : openId === undefined && !mayAsk ? (
          <RoleNote className="mt-auto pb-1">{readOnlyText}</RoleNote>
        ) : startsChat ? (
          <NewChat
            dashboardId={dashboardId}
            dashboardTitle={dashboardTitle}
            panel={panel}
            draft={{ value: draft, onChange: setDraft }}
            onSent={(request) => {
              const id = request.chat_id ?? request.id
              setStartedId(id)
              onOpenChat(id, { replace: true })
            }}
          />
        ) : (
          <OpenedChat
            chatId={openId}
            chat={open.data?.chat}
            missing={missing}
            dashboardId={dashboardId}
            mayAsk={mayAsk}
            justStarted={openId === startedId}
            hidden={hidden || listing}
            panel={panel}
            openThreadId={openThreadId}
            place={place}
          />
        )}
      </div>
    </div>
  )
}

function DashboardHistory({
  id,
  dashboardId,
  currentChatId,
  button,
  onOpenChat,
  onLeaveChat,
}: {
  id: string
  dashboardId: string
  currentChatId: string | undefined
  button: RefObject<HTMLButtonElement | null>
  onOpenChat: (chatId: string) => void
  onLeaveChat: () => void
}) {
  return (
    <div className="min-h-0 flex-1 overflow-y-auto px-4 pt-3 pb-4">
      <HistoryList
        panelId={id}
        heading={button}
        currentChatId={currentChatId}
        dashboard={{
          id: dashboardId,
          onOpenChat: (chatId) => {
            button.current?.focus()
            onOpenChat(chatId)
          },
          onLeaveChat,
        }}
      />
    </div>
  )
}

function ChatBar({
  chat,
  threadsOf,
  mayStart,
  onNew,
  historyButton,
  history,
}: {
  chat: Chat | undefined
  threadsOf: string | undefined
  mayStart: boolean
  onNew: () => void
  historyButton: RefObject<HTMLButtonElement | null>
  history: {
    panelId: string
    open: boolean
    any: boolean
    onToggle: () => void
  }
}) {
  return (
    <div className="flex flex-none items-center gap-2 px-4 pt-1 pb-1">
      <span className="inline-flex flex-none items-center gap-1 text-xs text-muted-foreground">
        <LockIcon aria-hidden="true" className="size-3" />
        {chat === undefined ? "Only you" : readersLabel(chat)}
      </span>
      <span className="ml-auto" />
      {threadsOf === undefined ? null : (
        <ChatThreadsButton chatId={threadsOf} />
      )}
      {history.any || history.open ? (
        <Button
          ref={historyButton}
          variant="ghost"
          size="sm"
          className="flex-none"
          aria-expanded={history.open}
          aria-controls={history.panelId}
          onClick={history.onToggle}
        >
          <HistoryIcon aria-hidden="true" />
          History
        </Button>
      ) : null}
      <Button
        variant="ghost"
        size="sm"
        className="flex-none"
        disabled={!mayStart}
        onClick={onNew}
      >
        <PlusIcon aria-hidden="true" />
        New chat
      </Button>
    </div>
  )
}

function useChatOrTurn(id: string | undefined) {
  const open = useChat(id)
  const turnLink =
    open.error instanceof ApiError && open.error.code === "not_found"
  const turn = useQuery({
    ...observebaseRequestQuery(id ?? ""),
    enabled: turnLink,
  })
  return {
    open,
    turnChatId: turnLink ? turn.data?.chat_id : undefined,
    missing: open.isError && (!turnLink || turn.isError),
  }
}

function UnlistedChats({
  query,
}: {
  query: ReturnType<typeof useDashboardChats>["query"]
}) {
  if (!query.isError) return <Skeleton className="h-24 rounded-card" />
  return (
    <LoadProblem
      title={couldNotLoad("your chats")}
      detail={loadProblemText(query.error)}
      retrying={query.isFetching}
      onRetry={() => void query.refetch()}
    />
  )
}

function OpenedChat({
  chatId,
  chat,
  missing,
  dashboardId,
  mayAsk,
  justStarted,
  hidden,
  panel,
  openThreadId,
  place,
}: Pick<Props, "dashboardId" | "openThreadId" | "place"> & {
  hidden: boolean
  panel: ChatPanel | null
  chatId: string
  chat: Chat | undefined
  missing: boolean
  mayAsk: boolean
  justStarted: boolean
}) {
  if (chat === undefined) {
    return missing ? (
      <RequestNotFound removed={false} />
    ) : (
      <Skeleton className="h-24 rounded-card" />
    )
  }
  const elsewhere = chat.dashboard_id !== dashboardId
  return (
    <>
      <ConversationBody
        key={chatId}
        chatId={chatId}
        size="panel"
        hidden={hidden}
        asks={!elsewhere && mayAsk}
        panel={elsewhere ? null : panel}
        justStarted={justStarted}
        opensIn={dashboardThreads}
        openThreadId={openThreadId}
        place={place}
      />
      {elsewhere ? <ElsewhereNote chat={chat} /> : null}
      {!elsewhere && !mayAsk ? (
        <RoleNote className="flex-none border-t py-3">{readOnlyText}</RoleNote>
      ) : null}
    </>
  )
}

function useMayAsk(dashboardId: string): boolean {
  const queryClient = useQueryClient()
  const comment = useQuery({
    ...latestDashboardQuery(queryClient, dashboardId),
    staleTime: Infinity,
    select: (envelope) => envelope.dashboard.permissions.comment,
  }).data
  return comment !== false
}

function NewChat({
  dashboardId,
  dashboardTitle,
  panel,
  draft,
  onSent,
}: {
  dashboardId: string
  dashboardTitle: string
  panel: ChatPanel | null
  draft: { value: string; onChange: (text: string) => void }
  onSent: (request: ObservebaseRequest) => void
}) {
  const contextChips = [
    {
      id: "dashboard",
      label: dashboardTitle,
      covers: { kind: "dashboard" as const, id: dashboardId },
    },
    ...panelChips(panel),
  ]
  const model = useComposer({
    subject: { kind: "dashboard", id: dashboardId },
    place: { kind: "chat", chatId: null },
    target: panelTarget(panel),
    contextChips,
    draft,
    gate: ungated,
    onSent: (sent) => (sent.via === "chat" ? onSent(sent.request) : undefined),
  })
  useFocusOnPanel(panel, model.field)
  const things = usePanelThings(dashboardId)
  return (
    <div className="flex min-h-0 flex-1 flex-col justify-end gap-3 pb-1">
      <Composer
        model={model}
        size="line"
        autoFocus
        things={things}
        placeholder={dashboardAsk}
      />
    </div>
  )
}

function ElsewhereNote({ chat }: { chat: Chat }) {
  return (
    <p className="flex flex-none items-center gap-1.5 border-t py-3 text-13 text-muted-foreground">
      Another chat
      <Link
        {...chatLink(chat.id)}
        className="text-foreground underline underline-offset-4"
      >
        About {aboutLabel(chat)}
      </Link>
    </p>
  )
}
