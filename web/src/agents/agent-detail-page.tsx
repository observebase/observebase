import { type ReactNode } from "react"
import { useQuery } from "@tanstack/react-query"
import { Link, useRouteContext } from "@tanstack/react-router"

import { ApiError, loadProblemText } from "@/api/errors"
import { useServerOffers } from "@/api/me"
import { AuthorMark } from "@/components/author-mark"
import { LoadProblem } from "@/components/load-problem"
import { PageHeader } from "@/components/page-header"
import { RelativeTime } from "@/components/relative-time"
import { buttonVariants } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { ModeSelect } from "@/connected-agents/mode-select"
import { observebaseAgentMark, type AuthorMarkModel } from "@/lib/author"
import { couldNotLoad } from "@/lib/copy"
import { roleAtLeast } from "@/lib/roles"
import { cn } from "@/lib/utils"

import { findAgent, type AgentRef, type FoundAgent } from "./agent-ref"
import { PresenceStatus, accountMark, grantMark } from "./agent-marks"
import { PowerState, modelLine } from "./power-state"
import { agentsQuery, connectedQuery, runTakingAccountsQuery } from "./queries"
import { RecentWork } from "./recent-work"
import { RunWaitSelect } from "./run-wait-select"
import { scopeLine, statCells, type Stats } from "./stats"

const columnClass = "flex w-full min-w-0 flex-col gap-6"

function NotFound() {
  return (
    <div className="flex min-h-full flex-col items-center justify-center gap-4 text-center">
      <h1 className="text-2xl font-semibold">Agent not found</h1>
      <p className="text-sm text-muted-foreground">
        This agent does not exist or is not yours to see.
      </p>
      <Link to="/agents" className={cn(buttonVariants({ variant: "outline" }))}>
        Back to Agent Studio
      </Link>
    </div>
  )
}

function Skeletons() {
  return (
    <div aria-busy="true" className={columnClass}>
      <Skeleton className="h-24 rounded-card" />
    </div>
  )
}

type Header = {
  mark: AuthorMarkModel
  name: string
  subtitle: string
  note: ReactNode
  controls: ReactNode
  status: ReactNode
}

function Stat({
  label,
  note,
  children,
}: {
  label: string
  note?: string | undefined
  children: ReactNode
}) {
  return (
    <div className="flex flex-col gap-0.5">
      <dt className="text-xs text-muted-foreground">{label}</dt>
      <dd className="text-lg font-semibold">{children}</dd>
      {note === undefined ? null : (
        <dd className="text-xs text-muted-foreground">{note}</dd>
      )}
    </div>
  )
}

function StatList({
  stats,
  extra,
}: {
  stats: Stats | null
  extra?: ReactNode
}) {
  const cells = statCells(stats)
  if (cells.length === 0 && extra === undefined) return null
  return (
    <dl className="grid grid-cols-2 gap-x-6 gap-y-3 @min-[560px]:grid-cols-4">
      {cells.map((cell) => (
        <Stat key={cell.label} label={cell.label} note={cell.note}>
          {cell.value}
        </Stat>
      ))}
      {extra}
    </dl>
  )
}

function headerOf(
  found: FoundAgent,
  userName: string,
  userId: string,
  offersMcp: boolean,
  isAdmin: boolean
): Header {
  switch (found.kind) {
    case "observer":
      return {
        mark: observebaseAgentMark,
        name: "Observer",
        subtitle: "Runs for anyone who asks",
        note: modelLine(found.row),
        controls: null,
        status: <PowerState enabled={found.row.enabled} />,
      }
    case "mcp":
      return {
        mark: grantMark(found.row.client_name, userId),
        name: found.row.client_name,
        subtitle: `Acts for ${userName}`,
        note: null,
        controls: offersMcp ? (
          <>
            <RunWaitSelect
              kind="mcp"
              name={found.row.client_name}
              matches={(row) => row.grant_id === found.row.grant_id}
            />
            <ModeSelect
              grantId={found.row.grant_id}
              mode={found.row.mode}
              name={found.row.client_name}
            />
            <Link
              to="/preferences"
              hash="connected-agents"
              className="text-13 underline underline-offset-4"
            >
              Manage in Preferences
            </Link>
          </>
        ) : null,
        status: (
          <PresenceStatus
            presence={found.row.presence}
            lastSeenAt={found.row.last_seen_at}
          />
        ),
      }
    case "service_account":
      return {
        mark: accountMark(found.row),
        name: found.row.name,
        subtitle: "Service account",
        note: null,
        controls: isAdmin ? (
          <RunWaitSelect
            kind="service_account"
            name={found.row.name}
            matches={(row) => row.service_account_id === found.row.id}
          />
        ) : null,
        status: (
          <PresenceStatus
            presence={found.row.presence}
            lastSeenAt={found.row.last_seen_at}
          />
        ),
      }
  }
}

function Details({ found }: { found: FoundAgent }) {
  switch (found.kind) {
    case "observer":
      return (
        <>
          <StatList stats={found.row.last_7_days} />
          <p className="text-xs text-muted-foreground">
            {scopeLine(found.row.scope)}
          </p>
        </>
      )
    case "mcp":
      return (
        <StatList
          stats={found.row.last_7_days}
          extra={
            <>
              <Stat label="Writes in 7 days">{found.row.writes_7d}</Stat>
              <Stat label="Connected">
                <RelativeTime iso={found.row.connected_at} />
              </Stat>
            </>
          }
        />
      )
    case "service_account":
      return <StatList stats={found.row.last_7_days} />
  }
}

function LoadedAgent({ found }: { found: FoundAgent }) {
  const { principal } = useRouteContext({ from: "/_authed" })
  const offersMcp = useServerOffers().mcp_server
  const header = headerOf(
    found,
    principal.name,
    principal.id,
    offersMcp,
    roleAtLeast(principal.role, "admin")
  )
  return (
    <div className={columnClass}>
      <PageHeader
        title={header.name}
        actions={
          <>
            {header.controls}
            <span className="text-13 text-muted-foreground">
              {header.status}
            </span>
          </>
        }
      />
      <div className="flex flex-wrap items-center gap-2 text-13 text-muted-foreground">
        <AuthorMark mark={header.mark} />
        <span>{header.subtitle}</span>
        {header.note ? (
          <>
            <span aria-hidden="true">·</span>
            <span>{header.note}</span>
          </>
        ) : null}
      </div>
      <Details found={found} />
      <RecentWork
        agentRef={
          found.kind === "observer"
            ? { kind: "observer" }
            : found.kind === "mcp"
              ? { kind: "mcp", id: found.row.grant_id }
              : { kind: "service_account", id: found.row.id }
        }
      />
    </div>
  )
}

export function AgentDetailPage({ agentRef }: { agentRef: AgentRef | null }) {
  const kind = agentRef?.kind
  const observer = useQuery({ ...agentsQuery(), enabled: kind === "observer" })
  const grants = useQuery({ ...connectedQuery(), enabled: kind === "mcp" })
  const accounts = useQuery({
    ...runTakingAccountsQuery(),
    enabled: kind === "service_account",
  })
  const query =
    kind === "mcp" ? grants : kind === "service_account" ? accounts : observer
  if (agentRef === null) return <NotFound />
  const found = findAgent(agentRef, {
    observer: observer.data?.observebase_agent ?? undefined,
    connected: grants.data,
    serviceAccounts: accounts.data,
  })
  if (found !== undefined) {
    return found === null ? <NotFound /> : <LoadedAgent found={found} />
  }
  if (query.error instanceof ApiError && query.error.status === 403) {
    return (
      <p className="text-13 text-muted-foreground">
        The Agents page is for signed-in users.
      </p>
    )
  }
  if (query.isError) {
    return (
      <div className={columnClass}>
        <LoadProblem
          title={couldNotLoad("this agent")}
          detail={loadProblemText(query.error)}
          retrying={query.isFetching}
          onRetry={() => void query.refetch()}
        />
      </div>
    )
  }
  return <Skeletons />
}
