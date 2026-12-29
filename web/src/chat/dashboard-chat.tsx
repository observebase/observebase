import { useEffect, useState } from "react"
import { useQuery, useQueryClient } from "@tanstack/react-query"
import { Link } from "@tanstack/react-router"
import { LockIcon, PlusIcon } from "lucide-react"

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
  const drafting = draft.trim() !== ""
  const { latestId, query } = useDashboardChats(dashboardId)
  const openId = fresh ? undefined : (chatId ?? latestId)
  const autoOpenId = chatToAutoOpen(chatId, latestId, drafting)
  useEffect(() => {
    if (autoOpenId !== undefined) onOpenChat(autoOpenId, { replace: true })
  }, [autoOpenId, onOpenChat])
  const open = useChat(openId)
  const turnLink =
    open.error instanceof ApiError && open.error.code === "not_found"
  const turn = useQuery({
    ...observebaseRequestQuery(openId ?? ""),
    enabled: turnLink,
  })
  const turnChatId = turnLink ? turn.data?.chat_id : undefined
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
  const elsewhere =
    open.data !== undefined && open.data.chat.dashboard_id !== dashboardId

  const readers =
    open.data === undefined ? "Only you" : readersLabel(open.data.chat)
  const unlisted = query.data === undefined && chatId === undefined
  const failed = unlisted && query.isError

  return (
    <div className="flex min-h-0 flex-1 flex-col">
      <div className="flex flex-none items-center gap-2 px-4 pt-1 pb-1">
        <span className="inline-flex flex-none items-center gap-1 text-xs text-muted-foreground">
          <LockIcon aria-hidden="true" className="size-3" />
          {readers}
        </span>
        <span className="ml-auto" />
        {openId === undefined || startsChat ? null : (
          <ChatThreadsButton chatId={openId} />
        )}
        <Button
          variant="ghost"
          size="sm"
          className="flex-none"
          disabled={openId === undefined}
          onClick={() => {
            setDraft("")
            setStartedId(undefined)
            onOpenChat(newChatId)
          }}
        >
          <PlusIcon aria-hidden="true" />
          New chat
        </Button>
      </div>
      <div className="flex min-h-0 flex-1 flex-col px-4 pt-3">
        {failed ? (
          <LoadProblem
            title={couldNotLoad("your chats")}
            detail={loadProblemText(query.error)}
            retrying={query.isFetching}
            onRetry={() => void query.refetch()}
          />
        ) : unlisted ? (
          <Skeleton className="h-24 rounded-card" />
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
          <>
            {open.data === undefined ? (
              open.isError && (!turnLink || turn.isError) ? (
                <RequestNotFound removed={false} />
              ) : (
                <Skeleton className="h-24 rounded-card" />
              )
            ) : (
              <ConversationBody
                key={openId}
                chatId={openId}
                size="panel"
                hidden={hidden}
                asks={!elsewhere && mayAsk}
                panel={elsewhere ? null : panel}
                justStarted={openId === startedId}
                opensIn={dashboardThreads}
                openThreadId={openThreadId}
                place={place}
              />
            )}
            {open.data !== undefined && elsewhere ? (
              <ElsewhereNote chat={open.data.chat} />
            ) : null}
            {open.data !== undefined && !elsewhere && !mayAsk ? (
              <RoleNote className="flex-none border-t py-3">
                {readOnlyText}
              </RoleNote>
            ) : null}
          </>
        )}
      </div>
    </div>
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
        contextChips={contextChips}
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
