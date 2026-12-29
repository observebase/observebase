import { SearchIcon } from "lucide-react"
import { useEffect, useEffectEvent, useState, type ReactNode } from "react"

import { StatusLabel } from "@/components/status-label"
import { Button } from "@/components/ui/button"
import { importedFilter } from "@/health/health-labels"
import { useListHealthLoad } from "@/health/list-health"
import { couldNotLoad } from "@/lib/copy"

import {
  DatasourceMenu,
  FolderMenu,
  MadeByMenu,
  ProblemMenu,
  TagsMenu,
} from "./list-filter-menus"
import { clampQuery, leavesOutAudit, type ListSearch } from "./list-filters"
import { SortMenu } from "./sort-menu"

const searchDelayMs = 250

function useSearchText(
  search: ListSearch,
  onSearchChange: (next: ListSearch) => void
) {
  const [text, setText] = useState(search.q ?? "")
  const [query, setQuery] = useState({ shown: search.q, sent: search.q })
  if (search.q !== query.shown) {
    setQuery({ shown: search.q, sent: search.q })
    if (search.q !== query.sent) setText(search.q ?? "")
  }
  const typed = text.trim() === "" ? undefined : text.trim()
  const send = useEffectEvent(() => {
    setQuery((current) => ({ ...current, sent: typed }))
    onSearchChange({ ...search, q: typed })
  })

  useEffect(() => {
    if (typed === search.q) return
    const timer = setTimeout(() => send(), searchDelayMs)
    return () => clearTimeout(timer)
  }, [typed, search.q])

  return [text, setText] as const
}

function ListStatus({ summary }: { summary: string | undefined }) {
  const health = useListHealthLoad()
  return (
    <span className="ml-auto flex items-center gap-x-2 text-xs text-muted-foreground">
      <span role="status" className="flex items-center gap-x-2">
        {summary}
        {health.failed ? (
          <StatusLabel tone="warning">{couldNotLoad("health")}</StatusLabel>
        ) : null}
      </span>
      {health.failed ? (
        <Button
          variant="ghost"
          size="xs"
          disabled={health.retrying}
          aria-busy={health.retrying}
          onClick={health.retry}
        >
          Retry
        </Button>
      ) : null}
    </span>
  )
}

type FilterRowProps = {
  search: ListSearch
  onSearchChange: (next: ListSearch) => void
  summary: string | undefined
  selection?: ReactNode
  folderLocked: boolean
  offerImported: boolean
}

export function FilterRow({
  search,
  onSearchChange,
  summary,
  selection,
  folderLocked,
  offerImported,
}: FilterRowProps) {
  const hideAudit = leavesOutAudit(search, folderLocked)
  const [text, setText] = useSearchText(search, onSearchChange)
  const repairQueue = search.kind === importedFilter

  return (
    <div className="relative mb-3">
      <div
        className="flex flex-wrap items-center gap-2"
        inert={selection !== undefined}
      >
        {repairQueue ? null : (
          <>
            <label className="flex h-8 w-[280px] max-w-full items-center gap-2 rounded-control border bg-background px-2.5 focus-within:border-ring focus-within:ring-2 focus-within:ring-ring">
              <SearchIcon
                aria-hidden="true"
                className="size-3.5 flex-none text-muted-foreground"
              />
              <span className="sr-only">Filter dashboards</span>
              <input
                type="text"
                value={text}
                autoComplete="off"
                placeholder="Filter by title or description"
                onChange={(event) => setText(clampQuery(event.target.value))}
                className="min-w-0 flex-1 border-0 bg-transparent text-13 outline-none placeholder:text-muted-foreground narrow:text-base"
              />
            </label>
            <MadeByMenu
              value={search.made_by}
              onChange={(made_by) => onSearchChange({ ...search, made_by })}
            />
            <DatasourceMenu
              excludeAudit={hideAudit}
              value={search.datasource}
              onChange={(datasource) =>
                onSearchChange({ ...search, datasource })
              }
            />
          </>
        )}
        {folderLocked ? null : (
          <FolderMenu
            value={search.folder}
            onChange={(folder) => onSearchChange({ ...search, folder })}
          />
        )}
        <ProblemMenu
          value={search.kind}
          offerImported={offerImported}
          onChange={(kind) => onSearchChange({ ...search, kind })}
        />
        {repairQueue ? null : (
          <>
            <TagsMenu
              excludeAudit={hideAudit}
              value={search.tag}
              onChange={(tag) => onSearchChange({ ...search, tag })}
            />
            <SortMenu
              value={search.sort}
              byFolder={!folderLocked}
              onChange={(sort) => onSearchChange({ ...search, sort })}
            />
          </>
        )}
        <ListStatus summary={summary} />
      </div>
      {selection === undefined ? null : (
        <div className="absolute inset-0 flex items-start bg-background">
          {selection}
        </div>
      )}
    </div>
  )
}
