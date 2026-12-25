import type { ReactNode } from "react"
import { Link } from "@tanstack/react-router"

import { AuthorMark } from "@/components/author-mark"
import { RelativeTime } from "@/components/relative-time"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { markOf } from "@/lib/author"
import { knowledgeLink, knowledgeProposalLink } from "@/lib/links"

import { kindText, suggestionText } from "./entry"
import type { KnowledgeProposalSummary, KnowledgeSummary } from "./queries"

const rowClass =
  "flex w-full flex-col gap-1 px-4 py-3 no-underline outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring"

function RowFrame({
  title,
  label,
  services,
  actor,
  at,
  note,
}: {
  title: string
  label: string
  services: readonly string[]
  actor: KnowledgeSummary["author"]
  at: string
  note?: ReactNode
}) {
  return (
    <>
      <span className="flex min-w-0 items-center gap-2">
        <span className="truncate text-13 font-medium">{title}</span>
        <Badge>{label}</Badge>
        {note}
      </span>
      <span className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted-foreground">
        <span className="inline-flex min-w-0 items-center gap-1.5">
          <AuthorMark mark={markOf(actor)} size={20} />
          <span className="truncate">{actor.label}</span>
        </span>
        <RelativeTime iso={at} />
        {services.length === 0 ? null : (
          <span className="min-w-0 wrap-anywhere">{services.join(", ")}</span>
        )}
      </span>
    </>
  )
}

export function KnowledgeRow({ entry }: { entry: KnowledgeSummary }) {
  return (
    <Link {...knowledgeLink(entry.id)} className={rowClass}>
      <RowFrame
        title={entry.title}
        label={kindText[entry.kind]}
        services={entry.services}
        actor={entry.author}
        at={entry.updated_at}
        note={
          entry.source_gone ? <Badge variant="outline">File gone</Badge> : null
        }
      />
    </Link>
  )
}

export function SuggestionRow({
  proposal,
}: {
  proposal: KnowledgeProposalSummary
}) {
  return (
    <Link {...knowledgeProposalLink(proposal.id)} className={rowClass}>
      <RowFrame
        title={proposal.title}
        label={suggestionText(proposal)}
        services={proposal.services}
        actor={proposal.actor}
        at={proposal.updated_at}
      />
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
