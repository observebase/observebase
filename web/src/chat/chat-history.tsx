import { useEffect, useId, useRef, useState, type RefObject } from "react"
import { useNavigate, useRouteContext } from "@tanstack/react-router"
import { BookmarkPlusIcon, HistoryIcon } from "lucide-react"

import { chatStatus } from "./start-model"
import { RelativeTime } from "@/components/relative-time"
import { StatusLabel } from "@/components/status-label"
import { Button } from "@/components/ui/button"
import { Input } from "@/components/ui/input"
import { Skeleton } from "@/components/ui/skeleton"
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs"
import { couldNotLoad } from "@/lib/copy"
import { chatLink } from "@/lib/links"
import { useNarrow } from "@/lib/use-narrow"
import { cn } from "@/lib/utils"
import { canSavePrompts } from "@/prompts/access"
import { usePromptPanel } from "@/prompts/prompt-panel-store"
import { useRouteHasPhoneHeader } from "@/shell/phone-header"
import { SidePanel } from "@/shell/side-panel"
import { TopRowActions } from "@/shell/top-row-actions"

import { groupChats } from "./chat-list"
import { ChatRenameForm, ChatRowMenu, chatRowId } from "./chat-row-menu"
import { historyTabs, useHistoryPanel } from "./history-store"
import { ImportHistory } from "./import-history"
import { useChatFeed, type Chat } from "./chats-queries"
import { promptToSave, savePromptButtonId } from "./save-prompt-target"
import { isOneOf } from "@/lib/parse"

const pageSize = 20
const searchDelayMs = 250

export function ChatHistory({
  currentChatId,
}: {
  currentChatId?: string | undefined
}) {
  const open = useHistoryPanel((state) => state.open)
  const setOpen = useHistoryPanel((state) => state.setOpen)
  const tab = useHistoryPanel((state) => state.tab)
  const setTab = useHistoryPanel((state) => state.setTab)
  const saving = usePromptPanel((state) => state.target !== null)
  const panelId = useId()
  const trigger = useRef<HTMLButtonElement>(null)
  const heading = useRef<HTMLHeadingElement>(null)
  const narrow = useNarrow()
  const headerOwnsPhone = useRouteHasPhoneHeader()

  return (
    <>
      {narrow && headerOwnsPhone ? null : (
        <TopRowActions>
          <Button
            ref={trigger}
            variant="ghost"
            size="sm"
            className="h-[30px] gap-1.5 text-13"
            aria-expanded={open}
            aria-controls={panelId}
            onClick={() => setOpen(!open)}
          >
            <HistoryIcon aria-hidden="true" />
            History
          </Button>
        </TopRowActions>
      )}
      {open ? (
        <SidePanel
          title="History"
          trigger={trigger}
          titleRef={heading}
          hidden={saving}
          onClose={() => setOpen(false)}
        >
          <Tabs
            value={tab}
            onValueChange={(value) => {
              if (isOneOf(historyTabs, value)) setTab(value)
            }}
          >
            <TabsList activateOnFocus aria-label="History" className="mb-1">
              <TabsTrigger value="chats">Chats</TabsTrigger>
              <TabsTrigger value="imports">Imports</TabsTrigger>
            </TabsList>
            <TabsContent value="chats">
              <HistoryList
                panelId={panelId}
                heading={heading}
                currentChatId={currentChatId}
              />
            </TabsContent>
            <TabsContent value="imports">
              <ImportHistory panelId={panelId} heading={heading} />
            </TabsContent>
          </Tabs>
        </SidePanel>
      ) : null}
    </>
  )
}

function useSearchText(): [string, (text: string) => void, string | undefined] {
  const [text, setText] = useState("")
  const [q, setQ] = useState<string | undefined>(undefined)
  useEffect(() => {
    const timer = setTimeout(() => {
      const trimmed = text.trim()
      setQ(trimmed === "" ? undefined : trimmed)
    }, searchDelayMs)
    return () => clearTimeout(timer)
  }, [text])
  return [text, setText, q]
}

type HistoryOfDashboard = {
  id: string
  onOpenChat: (chatId: string) => void
  onLeaveChat: () => void
}

export function HistoryList({
  panelId,
  heading,
  currentChatId,
  dashboard,
}: {
  panelId: string
  heading: RefObject<HTMLElement | null>
  currentChatId?: string | undefined
  dashboard?: HistoryOfDashboard | undefined
}) {
  const [text, setText, q] = useSearchText()
  return (
    <div id={panelId} className="flex flex-col gap-3">
      <Input
        type="search"
        aria-label="Search chats"
        placeholder="Search chats"
        value={text}
        onChange={(event) => setText(event.target.value)}
      />
      <HistoryResults
        key={q ?? ""}
        q={q}
        heading={heading}
        currentChatId={currentChatId}
        dashboard={dashboard}
      />
    </div>
  )
}

function HistoryResults({
  q,
  heading,
  currentChatId,
  dashboard,
}: {
  q: string | undefined
  heading: RefObject<HTMLElement | null>
  currentChatId?: string | undefined
  dashboard?: HistoryOfDashboard | undefined
}) {
  const groupIdPrefix = useId()
  const { chats, query } = useChatFeed(
    {
      ...(q === undefined ? {} : { q }),
      ...(dashboard === undefined
        ? { startedAtHome: true }
        : { dashboardId: dashboard.id, visibility: "private" }),
    },
    pageSize
  )
  const loadMoreFailed = query.isFetchNextPageError
  const loadMoreErrorId = useId()
  const rows = useRef<HTMLDivElement>(null)
  const loadMoreButton = useRef<HTMLButtonElement>(null)
  const retryButton = useRef<HTMLButtonElement>(null)
  const focusFrom = useRef<number | null>(null)
  const rowCount = chats.length
  const fetching = query.isFetching

  useEffect(() => {
    const from = focusFrom.current
    if (fetching || from === null) return
    focusFrom.current = null
    const active = document.activeElement
    const onBody = !active || active === document.body
    const focusRow = (index: number) => {
      const buttons =
        rows.current?.querySelectorAll<HTMLButtonElement>("[data-chat-row]")
      buttons?.[index]?.focus()
    }
    if (rowCount > from) {
      if (!onBody && active !== loadMoreButton.current) return
      focusRow(from)
    } else if (onBody) {
      if (rowCount > 0) focusRow(rowCount - 1)
      else (retryButton.current ?? heading.current)?.focus()
    }
  }, [rowCount, fetching, heading])

  const retry = () => {
    focusFrom.current = 0
    void query.refetch()
  }

  const loadMore = () => {
    focusFrom.current = rowCount
    void query.fetchNextPage()
  }

  if (query.isPending) {
    return (
      <div aria-busy="true" className="flex flex-col gap-2">
        {Array.from({ length: 5 }, (_, index) => (
          <Skeleton key={index} className="h-14" />
        ))}
      </div>
    )
  }

  if (query.data === undefined) {
    return (
      <div className="flex flex-col items-start gap-3">
        <p className="text-13 text-muted-foreground">
          {couldNotLoad("your chats")}.
        </p>
        <Button
          ref={retryButton}
          variant="outline"
          size="sm"
          disabled={query.isFetching}
          focusableWhenDisabled
          onClick={retry}
        >
          Retry
        </Button>
      </div>
    )
  }

  if (chats.length === 0) {
    return (
      <p className="text-13 text-muted-foreground">
        {q === undefined ? noChatsText(dashboard) : `No chats match "${q}".`}
      </p>
    )
  }

  return (
    <>
      <div ref={rows} className="flex flex-col gap-3">
        {groupChats(chats).map((group) => {
          const headingId = `${groupIdPrefix}-${group.key}`
          return (
            <section key={group.key} aria-labelledby={headingId}>
              <h3
                id={headingId}
                className="px-0.5 pb-1 text-xs font-medium text-muted-foreground"
              >
                {dashboard === undefined || group.key === "pinned"
                  ? group.label
                  : "Your chats"}
              </h3>
              <ul className="-mx-2 flex flex-col">
                {group.chats.map((chat) => (
                  <HistoryRow
                    key={chat.id}
                    chat={chat}
                    current={chat.id === currentChatId}
                    heading={heading}
                    dashboard={dashboard}
                  />
                ))}
              </ul>
            </section>
          )
        })}
      </div>
      {query.hasNextPage ? (
        <div className="flex flex-wrap items-center justify-center gap-x-3 gap-y-2">
          {loadMoreFailed ? (
            <p
              id={loadMoreErrorId}
              role="alert"
              className="text-xs text-destructive"
            >
              {couldNotLoad("more chats")}.
            </p>
          ) : null}
          <Button
            ref={loadMoreButton}
            variant="outline"
            size="sm"
            disabled={query.isFetchingNextPage}
            focusableWhenDisabled
            aria-busy={query.isFetchingNextPage}
            aria-describedby={loadMoreFailed ? loadMoreErrorId : undefined}
            onClick={loadMore}
          >
            Load more
          </Button>
        </div>
      ) : null}
    </>
  )
}

function noChatsText(dashboard: HistoryOfDashboard | undefined): string {
  return dashboard === undefined
    ? "No chats yet. Ask a question or for a dashboard to start one."
    : "No chats about this dashboard yet."
}

const rowActionClass =
  "opacity-0 group-hover/row:opacity-100 focus-visible:opacity-100 data-popup-open:opacity-100 [@media(hover:none)]:opacity-100"

function HistoryRow({
  chat,
  current,
  heading,
  dashboard,
}: {
  chat: Chat
  current: boolean
  dashboard: HistoryOfDashboard | undefined
  heading: RefObject<HTMLElement | null>
}) {
  const navigate = useNavigate()
  const { principal } = useRouteContext({ from: "/_authed" })
  const openPanel = usePromptPanel((state) => state.openPanel)
  const [renaming, setRenaming] = useState(false)
  const titleId = `history-title-${chat.id}`
  const prompt =
    dashboard === undefined && canSavePrompts(principal)
      ? promptToSave(chat)
      : null

  if (renaming) {
    return (
      <li className="flex items-start">
        <ChatRenameForm request={chat} onDone={() => setRenaming(false)} />
      </li>
    )
  }

  return (
    <li className="group/row relative flex items-start">
      <button
        type="button"
        id={chatRowId(chat.id)}
        data-chat-row
        aria-current={current ? "true" : undefined}
        className={cn(
          "flex min-w-0 flex-1 flex-col gap-1 rounded-control px-2 py-2.5 text-left outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring aria-[current=true]:bg-muted",
          prompt === null ? "pr-9" : "pr-16"
        )}
        onClick={() => {
          if (dashboard === undefined) void navigate(chatLink(chat.id))
          else dashboard.onOpenChat(chat.id)
        }}
      >
        <span id={titleId} className="line-clamp-2 text-13 wrap-anywhere">
          {chat.title}
        </span>
        <HistoryMeta
          chat={chat}
          dashboardTitle={dashboard === undefined ? chat.dashboard_title : null}
        />
      </button>
      <div className="absolute top-2 right-0 flex items-center">
        {prompt === null ? null : (
          <Button
            id={savePromptButtonId(chat.id)}
            size="icon-sm"
            aria-label="Save prompt"
            aria-describedby={titleId}
            className={rowActionClass}
            onClick={() =>
              openPanel({
                kind: "create",
                body: prompt,
                returnFocusId: savePromptButtonId(chat.id),
              })
            }
          >
            <BookmarkPlusIcon aria-hidden="true" />
          </Button>
        )}
        <ChatRowMenu
          request={chat}
          wholeChat
          current={current}
          onRename={() => setRenaming(true)}
          afterDelete={heading}
          onLeave={dashboard?.onLeaveChat}
          className={rowActionClass}
        />
      </div>
    </li>
  )
}

function HistoryMeta({
  chat,
  dashboardTitle,
}: {
  chat: Chat
  dashboardTitle: string | null
}) {
  const state =
    chat.last_turn === null ? null : chatStatus(chat.last_turn.state)
  return (
    <span className="flex flex-wrap items-center gap-x-3 gap-y-0.5 text-xs text-muted-foreground">
      {state === null ? null : (
        <StatusLabel tone={state.tone}>{state.word}</StatusLabel>
      )}
      {dashboardTitle !== null ? (
        <span className="max-w-[200px] truncate">{dashboardTitle}</span>
      ) : null}
      <RelativeTime iso={chat.last_turn_at} />
    </span>
  )
}
