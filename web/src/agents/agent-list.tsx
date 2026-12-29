import { useMemo, useRef, useState, type ReactNode } from "react"
import { useQuery, type UseQueryResult } from "@tanstack/react-query"
import { Link, useRouteContext } from "@tanstack/react-router"
import {
  CalendarClockIcon,
  EllipsisIcon,
  GaugeIcon,
  PauseIcon,
  ZapIcon,
} from "lucide-react"
import { toast } from "sonner"

import { ApiError, loadProblemText, problemText } from "@/api/errors"
import { useServerOffers } from "@/api/me"
import { AuthorMark } from "@/components/author-mark"
import { DataGrid, type DataGridColumn } from "@/components/data-grid/data-grid"
import { EmptyState } from "@/components/empty-state"
import { FilterToolbar } from "@/components/filter-toolbar"
import { LoadProblem } from "@/components/load-problem"
import { Pager } from "@/components/pager"
import { RelativeTime } from "@/components/relative-time"
import { SearchField } from "@/components/search-field"
import { Alert, AlertDescription } from "@/components/ui/alert"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLinkItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"
import { Skeleton } from "@/components/ui/skeleton"
import { foldersQuery } from "@/folders/queries"
import { markOfAuthor } from "@/lib/author"
import { couldNotLoad } from "@/lib/copy"
import { offsetPageState, pagingOf, pagingSearch } from "@/lib/paging"
import { roleAtLeast } from "@/lib/roles"
import { useNarrow } from "@/lib/use-narrow"
import { cn } from "@/lib/utils"
import {
  everyCustomAgentQuery,
  customAgentProblems,
  usePauseAllCustomAgents,
  usePauseCustomAgent,
  useResumeAllCustomAgents,
  useResumeCustomAgent,
  type CustomAgentSummary,
} from "@/studio/queries"
import { DeleteAgentDialog } from "@/studio/delete-agent"
import { RunNowButton } from "@/studio/run-now-button"
import { mayDo, customAgentStateText, usdText } from "@/studio/state"

import {
  agentKinds,
  agentStates,
  isFiltered,
  type AgentKind,
  type AgentListSearch,
  type AgentState,
} from "./agent-list-search"
import { AgentRowMark } from "./agent-marks"
import { agentCountText, ConfirmAll } from "./confirm-all"
import {
  agentKindText,
  agentSummary,
  budgetSpent,
  capText,
  isWorking,
  lastRunText,
  monthSpend,
  rowLink,
  spentShare,
  type SummaryPart,
} from "./agent-rows"
import { AgentStateLabel } from "./agent-state"
import {
  agentListPageQuery,
  type AgentListItem,
  type AgentsOverview,
} from "./queries"

const noCustomAgents: CustomAgentSummary[] = []

const all = "all"

type Props = {
  search: AgentListSearch
  onSearch: (next: AgentListSearch) => void
}

export function AgentList({ search, onSearch }: Props) {
  const { principal } = useRouteContext({ from: "/_authed" })
  const { page, pageSize } = pagingOf(search)
  const query = useQuery(
    agentListPageQuery(
      {
        ...(search.q === undefined ? {} : { q: search.q }),
        ...(search.kind === undefined ? {} : { kind: search.kind }),
        ...(search.owner === undefined ? {} : { owner: principal.id }),
        ...(search.state === undefined ? {} : { state: search.state }),
      },
      page,
      pageSize
    )
  )
  const saved = useQuery(everyCustomAgentQuery()).data ?? noCustomAgents
  const studio = useServerOffers().studio
  const filtered = isFiltered(search)

  function changeFilter(next: AgentListSearch) {
    onSearch({ ...next, page: undefined })
  }

  const clear = () =>
    onSearch({ page_size: search.page_size, connect: search.connect })

  return (
    <>
      {studio ? <PausedByAdmin agents={saved} /> : null}
      <FilterToolbar
        label="Agent filters"
        onClear={filtered ? clear : undefined}
      >
        <SearchField
          label="Search agents"
          value={search.q}
          onCommit={(q) => changeFilter({ ...search, q })}
        />
        <FilterSelect
          label="Kind"
          value={search.kind}
          options={agentKinds}
          allText="all"
          text={(kind: AgentKind) => agentKindText[kind]}
          onChange={(kind) => changeFilter({ ...search, kind })}
        />
        <FilterSelect
          label="Owner"
          value={search.owner}
          options={["me"]}
          allText="anyone"
          text={() => "you"}
          onChange={(owner) => changeFilter({ ...search, owner })}
        />
        <FilterSelect
          label="State"
          value={search.state}
          options={agentStates}
          allText="all"
          text={(state: AgentState) => customAgentStateText[state]}
          onChange={(state) => changeFilter({ ...search, state })}
        />
        {studio && roleAtLeast(principal.role, "admin") ? (
          <PauseAll agents={saved} />
        ) : null}
      </FilterToolbar>
      <AgentResults
        query={query}
        search={search}
        saved={saved}
        filtered={filtered}
        onClear={clear}
      />
    </>
  )
}

function AgentResults({
  query,
  search,
  saved,
  filtered,
  onClear,
}: {
  query: UseQueryResult<AgentsOverview>
  search: AgentListSearch
  saved: readonly CustomAgentSummary[]
  filtered: boolean
  onClear: () => void
}) {
  const { principal } = useRouteContext({ from: "/_authed" })
  const { page, pageSize } = pagingOf(search)
  const savedById = useMemo(
    () => new Map(saved.map((agent) => [agent.id, agent])),
    [saved]
  )
  const folders = useQuery(foldersQuery()).data
  const studio = useServerOffers().studio
  const narrow = useNarrow()
  const { data } = query

  if (data === undefined) {
    if (isSignedInOnly(query.error)) {
      return (
        <p className="text-13 text-muted-foreground">
          The Agents page is for signed-in users.
        </p>
      )
    }
    if (query.isError) {
      return (
        <LoadProblem
          title={couldNotLoad("the agents")}
          detail={loadProblemText(query.error)}
          retrying={query.isFetching}
          onRetry={() => void query.refetch()}
        />
      )
    }
    return <Skeleton aria-busy="true" className="h-28 rounded-card" />
  }
  if (data.total_count === 0) {
    return (
      <div className="rounded-card border bg-background">
        <EmptyState
          title={filtered ? "No agents match these filters." : "No agents"}
          action={
            filtered ? (
              <Button variant="ghost" size="sm" onClick={onClear}>
                Clear filters
              </Button>
            ) : null
          }
        >
          {filtered || !studio || roleAtLeast(principal.role, "editor")
            ? null
            : "Only Editors and Admins can create an agent."}
        </EmptyState>
      </div>
    )
  }

  const folderTitle = (id: string) =>
    folders?.find((folder) => folder.id === id)?.title ?? "one folder"
  return (
    <DataGrid
      label="Agents"
      rows={data.agents}
      columns={agentColumns(savedById, folderTitle, studio, narrow)}
      rowId={agentRowId}
      pager={
        <Pager
          state={offsetPageState({
            page,
            pageSize,
            total: data.total_count,
          })}
          noun="agents"
          qualifier=""
          busy={query.isFetching}
          navigation={{
            kind: "links",
            search: (nextPage, nextSize) => ({
              ...search,
              ...pagingSearch(nextPage, nextSize),
            }),
          }}
        />
      }
    />
  )
}

function isSignedInOnly(error: unknown): boolean {
  return (
    error instanceof ApiError &&
    error.status === 403 &&
    error.code === "user_session_required"
  )
}

function agentRowId(row: AgentListItem): string {
  return row.id
}

const widths = {
  mark: 44,
  name: 180,
  owner: 110,
  state: 190,
  lastRun: 140,
  month: 150,
  actions: 76,
}

const widthSlack = 8

const alwaysShown =
  widths.mark + widths.name + widths.state + widths.actions + widthSlack

const ownerShownFrom = alwaysShown + widths.owner
const lastRunShownFrom = ownerShownFrom + widths.lastRun
const monthShownFrom = lastRunShownFrom + widths.month

export function agentColumns(
  savedById: ReadonlyMap<string, CustomAgentSummary>,
  folderTitle: (id: string) => string,
  studio: boolean,
  narrow: boolean
): DataGridColumn<AgentListItem>[] {
  const name: DataGridColumn<AgentListItem> = {
    id: "agent",
    header: "Agent",
    minWidth: widths.name,
    flex: 2,
    autoHeight: true,
    cell: (row) => (
      <AgentName
        row={row}
        link={rowLink(row, studio)}
        summary={agentSummary(row, folderTitle)}
        marked={narrow}
      />
    ),
  }
  const mark: DataGridColumn<AgentListItem> = {
    id: "mark",
    header: "",
    width: widths.mark,
    cell: (row) => <AgentRowMark row={row} />,
  }
  return [
    ...(narrow ? [name] : [mark, name]),
    {
      id: "owner",
      header: "Owner",
      width: widths.owner,
      hideBelow: ownerShownFrom,
      cell: (row) => <OwnerCell row={row} />,
    },
    {
      id: "state",
      header: "State",
      width: widths.state,
      status: true,
      cell: (row) => (
        <AgentStateLabel state={row.state} working={isWorking(row)} />
      ),
    },
    {
      id: "last-run",
      header: "Last run",
      width: widths.lastRun,
      hideBelow: lastRunShownFrom,
      autoHeight: true,
      cell: (row) =>
        row.last_run === undefined ? null : row.last_run === null ? (
          <span className="text-muted-foreground">None yet</span>
        ) : (
          <span className="flex flex-col py-1.5">
            <span>{lastRunText(row.last_run)}</span>
            <span className="text-xs text-muted-foreground">
              <RelativeTime iso={row.last_run.created_at} />
            </span>
          </span>
        ),
    },
    {
      id: "month",
      header: "This month",
      width: widths.month,
      hideBelow: monthShownFrom,
      cell: (row) => <MonthCell row={row} />,
    },
    {
      id: "actions",
      header: "Actions",
      action: true,
      align: "right",
      width: widths.actions,
      cell: (row) => (
        <RowActions
          row={row}
          link={rowLink(row, studio)}
          saved={studio ? (savedById.get(row.id) ?? null) : null}
        />
      ),
    },
  ]
}

const triggerIcons = {
  rule: GaugeIcon,
  event: ZapIcon,
  schedule: CalendarClockIcon,
}

type RowLink = ReturnType<typeof rowLink>

function AgentName({
  row,
  link,
  summary,
  marked,
}: {
  row: AgentListItem
  link: RowLink
  summary: SummaryPart[]
  marked: boolean
}) {
  const name =
    link === null ? (
      <span className="font-medium wrap-anywhere">{row.name}</span>
    ) : (
      <Link
        {...link}
        className="font-medium wrap-anywhere no-underline hover:underline"
      >
        {row.name}
      </Link>
    )
  return (
    <span className="flex min-w-0 flex-col py-1.5">
      <span className="flex items-center gap-2">
        {marked ? <AgentRowMark row={row} /> : null}
        {name}
        <Badge>{agentKindText[row.kind]}</Badge>
      </span>
      {summary.length === 0 ? null : (
        <span className="flex min-w-0 flex-wrap items-center gap-x-2 text-xs text-muted-foreground">
          {summary.map((part, index) => {
            const Icon =
              part.trigger === null ? null : triggerIcons[part.trigger]
            return (
              <span key={index} className="inline-flex items-center gap-1">
                {Icon === null ? null : (
                  <Icon aria-hidden="true" className="size-3 flex-none" />
                )}
                {part.text}
              </span>
            )
          })}
        </span>
      )}
    </span>
  )
}

function OwnerCell({ row }: { row: AgentListItem }) {
  if (row.kind === "builtin") {
    return <span className="text-muted-foreground">Observebase</span>
  }
  if (row.owner === null) return null
  return (
    <span className="inline-flex min-w-0 items-center gap-1.5">
      <AuthorMark mark={markOfAuthor(row.owner)} size={20} />
      <span className="truncate">{row.owner.name}</span>
    </span>
  )
}

function MonthCell({ row }: { row: AgentListItem }) {
  const spend = monthSpend(row)
  switch (spend.kind) {
    case "none":
      return <span className="text-muted-foreground">No cap</span>
    case "hidden":
      return null
    case "unknown":
      return <span className="text-muted-foreground">Unknown</span>
    case "spent":
      if (spend.cap === null) {
        return (
          <span className="text-xs whitespace-nowrap">
            <span className="font-medium">{usdText(spend.spent)}</span>
            <span className="text-muted-foreground">, no limit</span>
          </span>
        )
      }
      return (
        <span className="flex w-full max-w-[140px] flex-col gap-1">
          <span className="text-xs whitespace-nowrap">
            <span className="font-medium">{usdText(spend.spent)}</span>
            <span className="text-muted-foreground">
              {" "}
              of {capText(spend.cap)}
            </span>
          </span>
          <span
            aria-hidden="true"
            className="h-1 overflow-hidden rounded-full bg-muted"
          >
            <span
              className={cn(
                "block h-full",
                budgetSpent(spend.spent, spend.cap)
                  ? "bg-status-warning"
                  : "bg-primary"
              )}
              style={{ width: `${spentShare(spend.spent, spend.cap)}%` }}
            />
          </span>
        </span>
      )
  }
}

function usePauseItems(saved: CustomAgentSummary | null): ReactNode[] {
  const pause = usePauseCustomAgent()
  const resume = useResumeCustomAgent()
  const fail = (error: unknown) =>
    toast.error(problemText(error, customAgentProblems))
  const items: ReactNode[] = []
  if (saved !== null && mayDo(saved, "pause")) {
    items.push(
      <DropdownMenuItem
        key="pause"
        disabled={pause.isPending}
        onClick={() => pause.mutate(saved.id, { onError: fail })}
      >
        Pause
      </DropdownMenuItem>
    )
  }
  if (saved !== null && mayDo(saved, "resume")) {
    items.push(
      <DropdownMenuItem
        key="resume"
        disabled={resume.isPending}
        onClick={() => resume.mutate(saved.id, { onError: fail })}
      >
        Resume
      </DropdownMenuItem>
    )
  }
  return items
}

function RowActions({
  row,
  link,
  saved,
}: {
  row: AgentListItem
  link: RowLink
  saved: CustomAgentSummary | null
}) {
  const { principal } = useRouteContext({ from: "/_authed" })
  const offersMcp = useServerOffers().mcp_server
  const pauseItems = usePauseItems(saved)
  const trigger = useRef<HTMLButtonElement>(null)
  const [deleting, setDeleting] = useState(false)
  const items: ReactNode[] = []
  if (link !== null) {
    items.push(
      <DropdownMenuLinkItem key="open" render={<Link {...link} />}>
        Open
      </DropdownMenuLinkItem>
    )
  }
  items.push(...pauseItems)
  if (row.kind === "mcp" && offersMcp) {
    items.push(
      <DropdownMenuLinkItem
        key="manage"
        render={<Link to="/preferences" hash="connected-agents" />}
      >
        Manage in Preferences
      </DropdownMenuLinkItem>
    )
  }
  if (row.kind === "service_account" && roleAtLeast(principal.role, "admin")) {
    items.push(
      <DropdownMenuLinkItem key="keys" render={<Link to="/keys" />}>
        API keys
      </DropdownMenuLinkItem>
    )
  }
  const deletable = saved !== null && mayDo(saved, "delete")
  if (deletable) {
    items.push(
      <DropdownMenuItem
        key="delete"
        variant="destructive"
        onClick={() => setDeleting(true)}
      >
        Delete agent
      </DropdownMenuItem>
    )
  }
  return (
    <span className="inline-flex gap-0.5">
      {saved !== null && mayDo(saved, "run") ? (
        <RunNowButton agent={saved} iconOnly />
      ) : null}
      {items.length === 0 ? null : (
        <DropdownMenu>
          <DropdownMenuTrigger
            render={
              <Button
                ref={trigger}
                variant="ghost"
                size="icon-sm"
                aria-label={`More for ${row.name}`}
              />
            }
          >
            <EllipsisIcon aria-hidden="true" />
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="min-w-max">
            {items}
          </DropdownMenuContent>
        </DropdownMenu>
      )}
      {deletable ? (
        <DeleteAgentDialog
          agent={row}
          open={deleting}
          onOpenChange={setDeleting}
          returnFocus={trigger}
        />
      ) : null}
    </span>
  )
}

function FilterSelect<T extends string>({
  label,
  value,
  options,
  allText,
  text,
  onChange,
}: {
  label: string
  value: T | undefined
  options: readonly T[]
  allText: string
  text: (option: T) => string
  onChange: (next: T | undefined) => void
}) {
  const items = [
    { value: all, label: `${label}: ${allText}` },
    ...options.map((option) => ({
      value: option,
      label: `${label}: ${text(option)}`,
    })),
  ]
  return (
    <Select
      items={items}
      value={value ?? all}
      onValueChange={(next) => {
        if (next === null) return
        onChange(options.find((option) => option === next))
      }}
    >
      <SelectTrigger aria-label={label} className="w-auto min-w-36">
        <SelectValue />
      </SelectTrigger>
      <SelectContent alignItemWithTrigger={false} align="start">
        {items.map((item) => (
          <SelectItem key={item.value} value={item.value}>
            {item.label}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}

function PausedByAdmin({ agents }: { agents: readonly CustomAgentSummary[] }) {
  const { principal } = useRouteContext({ from: "/_authed" })
  const resumeAll = useResumeAllCustomAgents()
  const held = agents.filter((agent) => agent.state === "paused_admin")
  if (held.length === 0) return null
  const since = held.reduce(
    (latest, agent) =>
      agent.state_changed_at > latest ? agent.state_changed_at : latest,
    ""
  )
  return (
    <Alert className="mb-3">
      <AlertDescription className="flex flex-wrap items-center justify-between gap-3">
        <span>
          {held.length === 1
            ? "An Admin paused 1 custom agent"
            : `An Admin paused ${held.length} custom agents`}{" "}
          <span className="lowercase">
            <RelativeTime iso={since} />
          </span>
        </span>
        {roleAtLeast(principal.role, "admin") ? (
          <ConfirmAll
            mutation={resumeAll}
            variant="outline"
            size="sm"
            trigger="Resume all"
            title={`Resume ${agentCountText(held.length)}?`}
            description="They wake on their triggers again, and the budget check pauses again any agent that has used its month."
            action="Resume all"
          />
        ) : null}
      </AlertDescription>
    </Alert>
  )
}

function PauseAll({ agents }: { agents: readonly CustomAgentSummary[] }) {
  const pauseAll = usePauseAllCustomAgents()
  const pausing = agents.filter(
    (agent) => agent.state === "active" || agent.state === "paused_budget"
  ).length
  if (pausing === 0) return null
  return (
    <ConfirmAll
      mutation={pauseAll}
      variant="ghost"
      className="ml-auto"
      trigger={
        <>
          <PauseIcon aria-hidden="true" />
          Pause all
        </>
      }
      title={`Pause ${agentCountText(pausing)}?`}
      description="They stop waking on their triggers until an Admin resumes them. Agents their owners paused stay as they are."
      action="Pause all"
    />
  )
}
