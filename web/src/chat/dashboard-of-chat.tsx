import { Link } from "@tanstack/react-router"
import { PanelsTopLeftIcon } from "lucide-react"

import { dashboardLink } from "@/lib/links"
import { cn } from "@/lib/utils"

import type { Chat } from "./chats-queries"

type DashboardRef = { id: string; title: string }

export function dashboardOf(
  chat: Pick<Chat, "dashboard_id" | "dashboard_title">
): DashboardRef | null {
  return chat.dashboard_id === null || chat.dashboard_title === null
    ? null
    : { id: chat.dashboard_id, title: chat.dashboard_title }
}

export function DashboardOfChat({
  dashboard,
  className,
}: {
  dashboard: DashboardRef
  className?: string
}) {
  return (
    <Link
      {...dashboardLink(dashboard.id, dashboard.title)}
      title={dashboard.title}
      className={cn(
        "flex min-w-0 items-center gap-1.5 rounded-sm text-muted-foreground outline-none hover:text-foreground hover:underline focus-visible:ring-2 focus-visible:ring-ring",
        className
      )}
    >
      <PanelsTopLeftIcon aria-hidden="true" className="size-3.5 flex-none" />
      <span className="truncate">{dashboard.title}</span>
    </Link>
  )
}
