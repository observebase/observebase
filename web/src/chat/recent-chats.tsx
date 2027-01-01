import { Link } from "@tanstack/react-router"
import { PanelsTopLeftIcon, SearchIcon, TargetIcon } from "lucide-react"
import { useId } from "react"

import { couldNotLoad } from "@/lib/copy"
import { chatLink } from "@/lib/links"
import { chatKind, chatStatus, chatWindow } from "./start-model"
import { RelativeTime } from "@/components/relative-time"
import { StatusLabel } from "@/components/status-label"
import { Button, buttonVariants } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { cn } from "@/lib/utils"
import { signalOf, type Signal } from "@/signals/signal"

import { useChats, type Chat } from "./chats-queries"
import { DashboardOfChat, dashboardOf } from "./dashboard-of-chat"

const recentLimit = 5
const signalScanLimit = 50

const kindIcons = {
  ask: { Icon: SearchIcon, label: "Ask" },
  investigate: { Icon: TargetIcon, label: "Investigation" },
  dashboard: { Icon: PanelsTopLeftIcon, label: "About a dashboard" },
}

function RecentChatRow({ chat }: { chat: Chat }) {
  const kind = chatKind(chat)
  const { Icon, label } = kindIcons[kind]
  const window = chatWindow(chat.scope)
  const dashboard = dashboardOf(chat)
  const state =
    chat.last_turn === null ? null : chatStatus(chat.last_turn.state)
  return (
    <div className="relative flex min-h-10 flex-wrap items-center gap-x-3 gap-y-0.5 rounded-control px-3 py-2 hover:bg-muted narrow:px-0">
      <Icon
        role="img"
        aria-label={label}
        className="size-3.5 flex-none text-muted-foreground"
      />
      <Link
        {...chatLink(chat.id)}
        className="min-w-0 flex-1 truncate text-sm outline-none after:absolute after:inset-0 after:rounded-control focus-visible:after:ring-2 focus-visible:after:ring-ring"
      >
        {chat.title}
      </Link>
      <span className="flex flex-none items-center gap-3 text-xs text-muted-foreground narrow:basis-full narrow:pl-[26px]">
        {dashboard === null ? null : (
          <DashboardOfChat
            dashboard={dashboard}
            className="relative max-w-[200px]"
          />
        )}
        {window === null ? null : (
          <span className="font-mono text-11">{window}</span>
        )}
        {state === null ? null : (
          <span className="w-[112px] narrow:w-auto">
            <StatusLabel tone={state.tone}>{state.word}</StatusLabel>
          </span>
        )}
        <span className="min-w-[60px] text-right whitespace-nowrap narrow:ml-auto narrow:min-w-0">
          <RelativeTime iso={chat.last_turn_at} />
        </span>
      </span>
    </div>
  )
}

export function RecentChats({ signal }: { signal?: Signal }) {
  const headingId = useId()
  const { chats: listed, query } = useChats(
    { startedAtHome: true },
    signal === undefined ? recentLimit : signalScanLimit
  )
  const chats =
    signal === undefined
      ? listed
      : listed
          .filter((chat) => signalOf(chat.scope) === signal)
          .slice(0, recentLimit)

  const failed = query.data === undefined && !query.isPending

  if (query.data !== undefined && chats.length === 0) return null

  return (
    <section
      aria-labelledby={headingId}
      className="-ml-3 flex flex-col gap-0.5 narrow:ml-0"
    >
      <div className="flex items-center px-3 narrow:px-0">
        <h2 id={headingId} className="flex-1 text-13 font-medium">
          {signal === undefined
            ? "Your recent chats"
            : `Your recent chats about ${signal}`}
        </h2>
        <Link
          to="/chats"
          className={cn(
            buttonVariants({ variant: "ghost", size: "sm" }),
            "-mr-2.5"
          )}
        >
          All chats
        </Link>
      </div>
      {failed ? (
        <div className="flex items-center gap-3 px-3 py-2.5 narrow:px-0">
          <p className="text-xs text-muted-foreground">
            {couldNotLoad("recent chats")}.
          </p>
          <Button
            variant="outline"
            size="xs"
            disabled={query.isFetching}
            focusableWhenDisabled
            onClick={() => void query.refetch()}
          >
            Retry
          </Button>
        </div>
      ) : (
        <ul aria-busy={query.isPending} className="flex flex-col gap-0.5">
          {query.isPending
            ? Array.from({ length: 3 }, (_, index) => (
                <li key={index} className="px-3 py-1 narrow:px-0">
                  <Skeleton className="h-8" />
                </li>
              ))
            : chats.map((chat) => (
                <li key={chat.id}>
                  <RecentChatRow chat={chat} />
                </li>
              ))}
        </ul>
      )}
    </section>
  )
}
