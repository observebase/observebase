import { useCallback } from "react"
import { useInfiniteQuery } from "@tanstack/react-query"
import { Link } from "@tanstack/react-router"

import { loadProblemText } from "@/api/errors"
import { EmptyState } from "@/components/empty-state"
import { FilterToolbar } from "@/components/filter-toolbar"
import { LoadProblem } from "@/components/load-problem"
import { PageHeader } from "@/components/page-header"
import { SearchField } from "@/components/search-field"
import { Badge } from "@/components/ui/badge"
import { buttonVariants } from "@/components/ui/button"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"
import { Skeleton } from "@/components/ui/skeleton"
import { couldNotLoad } from "@/lib/copy"
import { useDocumentTitle } from "@/lib/document-title"
import { cn } from "@/lib/utils"

import { kindsText, knowledgeKinds, type KnowledgeFilter } from "./entry"
import { KnowledgeRow, RowList, ShowMore } from "./knowledge-rows"
import { knowledgeListQuery } from "./queries"
import { useKnowledgeLive } from "./use-knowledge-live"
import { WaitingSuggestions } from "./waiting-suggestions"

type Props = {
  filter: KnowledgeFilter
  onFilter: (next: KnowledgeFilter) => void
}

const all = "all"

const kindItems = [
  { value: all, label: "Kind: all" },
  ...knowledgeKinds.map((kind) => ({
    value: kind,
    label: `Kind: ${kindsText[kind]}`,
  })),
]

function KindSelect({
  value,
  onChange,
}: {
  value: KnowledgeFilter["kind"]
  onChange: (next: KnowledgeFilter["kind"]) => void
}) {
  return (
    <Select
      items={kindItems}
      value={value ?? all}
      onValueChange={(next) => {
        if (next === null) return
        onChange(knowledgeKinds.find((kind) => kind === next))
      }}
    >
      <SelectTrigger aria-label="Kind" className="w-auto min-w-36">
        <SelectValue />
      </SelectTrigger>
      <SelectContent alignItemWithTrigger={false} align="start">
        {kindItems.map((item) => (
          <SelectItem key={item.value} value={item.value}>
            {item.label}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}

function Entries({ filter }: { filter: KnowledgeFilter }) {
  const query = useInfiniteQuery(knowledgeListQuery(filter))
  if (query.data === undefined) {
    return query.isError ? (
      <LoadProblem
        title={couldNotLoad("the knowledge")}
        detail={loadProblemText(query.error)}
        retrying={query.isFetching}
        onRetry={() => void query.refetch()}
      />
    ) : (
      <Skeleton aria-busy="true" className="h-28 rounded-card" />
    )
  }
  const entries = query.data.pages.flatMap((page) => page.knowledge)
  if (entries.length === 0) {
    if (filter.q !== undefined || filter.service !== undefined) {
      return <EmptyState framed title="Nothing matches these filters." />
    }
    if (filter.kind !== undefined) {
      return <EmptyState framed title={`No ${kindsText[filter.kind]} yet.`} />
    }
    return (
      <EmptyState framed title="No knowledge yet.">
        Write down a runbook or a lesson. Agents read the ones that fit when
        they start, and suggest new ones for you to review.
      </EmptyState>
    )
  }
  return (
    <div className="flex flex-col gap-3">
      <RowList label="Runbooks and lessons">
        {entries.map((entry) => (
          <li key={entry.id}>
            <KnowledgeRow entry={entry} />
          </li>
        ))}
      </RowList>
      <ShowMore query={query} />
    </div>
  )
}

export function KnowledgePage({ filter, onFilter }: Props) {
  useDocumentTitle("Knowledge - Observebase")
  useKnowledgeLive()
  const first = useInfiniteQuery(knowledgeListQuery(filter)).data?.pages[0]
  const search = useCallback(
    (q: string | undefined) => onFilter({ ...filter, q }),
    [filter, onFilter]
  )
  const filtered = Object.values(filter).some((value) => value !== undefined)
  return (
    <>
      <PageHeader
        title="Knowledge Base"
        actions={
          first?.can_create === true || first?.can_suggest === true ? (
            <Link to="/knowledge/new" className={cn(buttonVariants())}>
              {first.can_create ? "New entry" : "Suggest an entry"}
            </Link>
          ) : null
        }
      />
      <div className="mb-6 empty:hidden">
        <WaitingSuggestions />
      </div>
      <section aria-label="Entries">
        <FilterToolbar
          label="Knowledge filters"
          onClear={filtered ? () => onFilter({}) : undefined}
        >
          <SearchField
            label="Search runbooks and lessons"
            value={filter.q}
            onCommit={search}
          />
          <KindSelect
            value={filter.kind}
            onChange={(kind) => onFilter({ ...filter, kind })}
          />
          {filter.service === undefined ? null : (
            <Badge>Service: {filter.service}</Badge>
          )}
        </FilterToolbar>
        <Entries filter={filter} />
      </section>
    </>
  )
}
