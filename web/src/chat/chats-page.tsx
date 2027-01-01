import { useMemo, useRef, useState, type ReactElement } from "react"
import { Link, useRouteContext } from "@tanstack/react-router"
import {
  BotIcon,
  ChartGanttIcon,
  ChartLineIcon,
  FileTextIcon,
  GitPullRequestArrowIcon,
  HouseIcon,
  LogsIcon,
  PanelsTopLeftIcon,
  PinIcon,
  PlusIcon,
  type LucideIcon,
} from "lucide-react"

import { couldNotLoad } from "@/lib/copy"
import { chatLink } from "@/lib/links"
import { signalOf, type Signal } from "@/signals/signal"
import { loadProblemText } from "@/api/errors"
import { DataGrid, type DataGridColumn } from "@/components/data-grid/data-grid"
import { TruncatedText } from "@/components/data-grid/truncated-text"
import { EmptyState } from "@/components/empty-state"
import { FilterToolbar } from "@/components/filter-toolbar"
import { LoadProblem } from "@/components/load-problem"
import { PageHeader } from "@/components/page-header"
import { Pager } from "@/components/pager"
import { RelativeTime } from "@/components/relative-time"
import { SearchField } from "@/components/search-field"
import { buttonVariants } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs"
import {
  offsetPageState,
  pagingOf,
  pagingSearch,
  type PageSize,
} from "@/lib/paging"
import { roleAtLeast } from "@/lib/roles"
import { cn } from "@/lib/utils"

import { ArchivedChatMenu } from "./archived-chat-menu"
import { ChatRenameForm, ChatRowMenu, chatRowId } from "./chat-row-menu"
import { aboutLabel, threadsText } from "./chat-rows"
import { DashboardOfChat, dashboardOf } from "./dashboard-of-chat"
import { useChats, type Chat } from "./chats-queries"
import type { ChatsSearch } from "./chats-search"
import { ParticipantMarks } from "./participant-marks"

type Props = {
  search: ChatsSearch
  onSearch: (next: ChatsSearch) => void
}

const skeletonRows = 3
const scopeMine = "mine"
const scopeAll = "all"
const openChats = "open"
const archivedChats = "archived"

const signalIcons: Record<Signal, LucideIcon> = {
  logs: LogsIcon,
  traces: ChartGanttIcon,
  metrics: ChartLineIcon,
}

const aboutIcons: Record<Chat["subject"]["kind"], LucideIcon> = {
  home: HouseIcon,
  dashboard: PanelsTopLeftIcon,
  observation: FileTextIcon,
  proposal: GitPullRequestArrowIcon,
  agent: BotIcon,
}

export function ChatsPage({ search, onSearch }: Props) {
  const { principal } = useRouteContext({ from: "/_authed" })
  const readsEveryone = roleAtLeast(principal.role, "superuser")
  const everyone = readsEveryone && search.scope === "all"
  const archived = search.state === "archived"
  const { page, pageSize: size } = pagingOf(search)
  const filtered = search.q !== undefined
  const { chats, query } = useChats(
    {
      ...(search.q === undefined ? {} : { q: search.q }),
      ...(everyone ? { scope: "all" } : {}),
      ...(archived
        ? { archived: true, visibility: "private" }
        : { startedAtHome: true }),
    },
    size,
    page
  )

  const newChat = (
    <Link to="/" className={cn(buttonVariants())}>
      <PlusIcon aria-hidden="true" />
      New chat
    </Link>
  )

  function clearFilters() {
    onSearch({
      scope: search.scope,
      state: search.state,
    })
  }

  function changeFilter(next: ChatsSearch) {
    onSearch({ ...next, page: undefined })
  }

  return (
    <>
      <PageHeader title="Chats" actions={newChat} />
      <FilterToolbar
        label="Chat filters"
        onClear={filtered ? clearFilters : undefined}
      >
        <SearchField
          label="Search chats"
          value={search.q}
          onCommit={(q) => changeFilter({ ...search, q })}
        />
        {readsEveryone ? (
          <Tabs
            value={everyone ? scopeAll : scopeMine}
            onValueChange={(next) =>
              changeFilter({
                ...search,
                scope: next === scopeAll ? "all" : undefined,
              })
            }
          >
            <TabsList aria-label="Whose chats">
              <TabsTrigger value={scopeMine}>Mine</TabsTrigger>
              <TabsTrigger value={scopeAll}>Everyone</TabsTrigger>
            </TabsList>
          </Tabs>
        ) : null}
        <Tabs
          value={archived ? archivedChats : openChats}
          onValueChange={(next) =>
            changeFilter({
              ...search,
              state: next === archivedChats ? "archived" : undefined,
            })
          }
        >
          <TabsList aria-label="Open or archived">
            <TabsTrigger value={openChats}>Open</TabsTrigger>
            <TabsTrigger value={archivedChats}>Archived</TabsTrigger>
          </TabsList>
        </Tabs>
      </FilterToolbar>
      <ChatsResults
        search={search}
        chats={chats}
        query={query}
        everyone={everyone}
        archived={archived}
        filtered={filtered}
      />
    </>
  )
}

function ChatsResults({
  search,
  chats,
  query,
  everyone,
  archived,
  filtered,
}: {
  search: ChatsSearch
  everyone: boolean
  archived: boolean
  filtered: boolean
} & ReturnType<typeof useChats>) {
  const { page, pageSize } = pagingOf(search)
  if (query.data === undefined) {
    if (!query.isError) return <ChatsSkeleton />
    return (
      <LoadProblem
        title={couldNotLoad("chats")}
        detail={loadProblemText(query.error)}
        retrying={query.isFetching}
        onRetry={() => void query.refetch()}
      />
    )
  }
  if (chats.length === 0 && page === 1) {
    return (
      <div className="rounded-card border bg-background">
        <EmptyState title={emptyChatsText(filtered, archived)} />
      </div>
    )
  }
  return (
    <ChatTable
      chats={chats}
      everyone={everyone}
      archived={archived}
      pager={
        <ChatsPager
          search={search}
          page={page}
          size={pageSize}
          total={query.data.total_count}
          busy={query.isFetching}
        />
      }
    />
  )
}

function ChatsPager({
  search,
  page,
  size,
  total,
  busy,
}: {
  search: ChatsSearch
  page: number
  size: PageSize
  total: number
  busy: boolean
}) {
  return (
    <Pager
      state={offsetPageState({ page, pageSize: size, total })}
      noun="chats"
      qualifier=""
      busy={busy}
      navigation={{
        kind: "links",
        search: (nextPage, nextSize) => ({
          ...(search.q === undefined ? {} : { q: search.q }),
          ...(search.scope === undefined ? {} : { scope: search.scope }),
          ...(search.state === undefined ? {} : { state: search.state }),
          ...pagingSearch(nextPage, nextSize),
        }),
      }}
    />
  )
}

function emptyChatsText(filtered: boolean, archived: boolean): string {
  if (filtered) return "No chats match these filters."
  if (archived) return "No archived chats."
  return "No chats yet."
}

function AboutChip({ chat }: { chat: Chat }) {
  const dashboard = dashboardOf(chat)
  if (dashboard !== null) return <DashboardOfChat dashboard={dashboard} />
  const signal = chat.subject.kind === "home" ? signalOf(chat.scope) : null
  const Icon =
    signal === null ? aboutIcons[chat.subject.kind] : signalIcons[signal]
  return (
    <span className="flex min-w-0 items-center gap-1.5 text-muted-foreground">
      <Icon aria-hidden="true" className="size-3.5 flex-none" />
      <TruncatedText>{aboutLabel(chat)}</TruncatedText>
    </span>
  )
}

const rowActionClass =
  "opacity-0 [.ag-row-hover_&]:opacity-100 [[data-narrow-row]:hover_&]:opacity-100 focus-visible:opacity-100 data-popup-open:opacity-100 [@media(hover:none)]:opacity-100"

function ChatTitle({
  chat,
  everyone,
  renaming,
  onRenamed,
}: {
  chat: Chat
  everyone: boolean
  renaming: boolean
  onRenamed: () => void
}) {
  if (renaming) return <ChatRenameForm request={chat} onDone={onRenamed} />
  return (
    <div className="flex min-w-0 flex-col">
      <Link
        id={chatRowId(chat.id)}
        {...chatLink(chat.id)}
        className={chatLinkClass}
      >
        {chat.pinned_at !== null ? (
          <PinIcon
            aria-label="Pinned"
            className="size-3.5 flex-none text-muted-foreground"
          />
        ) : null}
        <TruncatedText>{chat.title}</TruncatedText>
      </Link>
      {everyone && chat.owner.name !== "" ? (
        <TruncatedText className="-mt-1 pb-1.5 text-xs text-muted-foreground">
          {chat.owner.name}
        </TruncatedText>
      ) : null}
    </div>
  )
}

const chatLinkClass =
  "flex w-full min-w-0 items-center gap-1.5 rounded-sm py-1.5 font-medium outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring"

const chatId = (chat: Chat) => chat.id

function ChatTable({
  chats,
  everyone,
  archived,
  pager,
}: {
  chats: readonly Chat[]
  everyone: boolean
  archived: boolean
  pager: ReactElement
}) {
  const table = useRef<HTMLDivElement>(null)
  const [renamingId, setRenamingId] = useState<string | null>(null)
  const columns = useMemo<DataGridColumn<Chat>[]>(
    () => [
      {
        id: "chat",
        header: "Chat",
        minWidth: 240,
        flex: 3,
        autoHeight: true,
        cell: (chat) => (
          <ChatTitle
            chat={chat}
            everyone={everyone}
            renaming={renamingId === chat.id}
            onRenamed={() => setRenamingId(null)}
          />
        ),
      },
      {
        id: "about",
        header: "About",
        minWidth: 160,
        flex: 2,
        cell: (chat) => <AboutChip chat={chat} />,
      },
      {
        id: "threads",
        header: "Threads",
        width: 120,
        align: "right",
        cell: (chat) => (
          <span className="whitespace-nowrap text-muted-foreground tabular-nums">
            {threadsText(chat.threads)}
          </span>
        ),
      },
      {
        id: "lastMessage",
        header: "Last message",
        width: 170,
        align: "right",
        cell: (chat) => (
          <span className="flex items-center gap-2 whitespace-nowrap text-muted-foreground">
            <ParticipantMarks participants={chat.participants} />
            <RelativeTime iso={chat.last_turn_at} />
          </span>
        ),
      },
      {
        id: "actions",
        header: "Actions",
        headerCell: () => <span className="sr-only">Actions</span>,
        width: 56,
        action: true,
        cell: (chat) =>
          archived ? (
            chat.read_only ? null : (
              <ArchivedChatMenu
                chat={chat}
                afterUnarchive={table}
                className={rowActionClass}
              />
            )
          ) : chat.read_only || renamingId === chat.id ? null : (
            <ChatRowMenu
              request={chat}
              wholeChat
              current={false}
              onRename={() => setRenamingId(chat.id)}
              afterDelete={table}
              className={rowActionClass}
            />
          ),
      },
    ],
    [everyone, archived, renamingId]
  )
  return (
    <DataGrid
      label="Chats"
      ref={table}
      rows={chats}
      columns={columns}
      rowId={chatId}
      pager={pager}
    />
  )
}

function ChatsSkeleton() {
  return (
    <div
      aria-busy="true"
      className="overflow-hidden rounded-card border bg-card"
    >
      {Array.from({ length: skeletonRows }, (_, index) => (
        <Skeleton
          key={index}
          className={cn("h-11 rounded-none", index > 0 && "border-t")}
        />
      ))}
    </div>
  )
}
