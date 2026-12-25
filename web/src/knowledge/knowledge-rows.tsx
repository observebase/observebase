import type { ReactNode } from "react"
import { Link } from "@tanstack/react-router"

import { AuthorMark } from "@/components/author-mark"
import { RelativeTime } from "@/components/relative-time"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { markOf } from "@/lib/author"
import { knowledgeLink } from "@/lib/links"

import { kindText } from "./entry"
import type { KnowledgeSummary } from "./queries"

const rowClass =
  "flex w-full flex-col gap-1 px-4 py-3 no-underline outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring"

export function KnowledgeRow({ entry }: { entry: KnowledgeSummary }) {
  return (
    <Link {...knowledgeLink(entry.id)} className={rowClass}>
      <span className="flex min-w-0 items-center gap-2">
        <span className="truncate text-13 font-medium">{entry.title}</span>
        <Badge>{kindText[entry.kind]}</Badge>
        {entry.source_gone ? <Badge variant="outline">File gone</Badge> : null}
      </span>
      <span className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted-foreground">
        <span className="inline-flex min-w-0 items-center gap-1.5">
          <AuthorMark mark={markOf(entry.author)} size={20} />
          <span className="truncate">{entry.author.label}</span>
        </span>
        <RelativeTime iso={entry.updated_at} />
        {entry.services.length === 0 ? null : (
          <span className="min-w-0 wrap-anywhere">
            {entry.services.join(", ")}
          </span>
        )}
      </span>
    </Link>
  )
}

export function RowList({
  label,
  children,
}: {
  label: string
  children: ReactNode
}) {
  return (
    <ul
      aria-label={label}
      className="divide-y overflow-hidden rounded-card border bg-card"
    >
      {children}
    </ul>
  )
}

export function ShowMore({
  query,
}: {
  query: {
    hasNextPage: boolean
    isFetchingNextPage: boolean
    fetchNextPage: () => unknown
  }
}) {
  if (!query.hasNextPage) return null
  return (
    <Button
      variant="outline"
      size="sm"
      className="self-start"
      disabled={query.isFetchingNextPage}
      focusableWhenDisabled
      onClick={() => void query.fetchNextPage()}
    >
      Show more
    </Button>
  )
}
