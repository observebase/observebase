import { useInfiniteQuery, useQuery } from "@tanstack/react-query"
import { Link } from "@tanstack/react-router"
import { toast } from "sonner"

import { loadProblemText, problemText } from "@/api/errors"
import { AuthorMark } from "@/components/author-mark"
import { LoadProblem } from "@/components/load-problem"
import { RelativeTime } from "@/components/relative-time"
import { Badge } from "@/components/ui/badge"
import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { datasourcesQuery } from "@/datasources/queries"
import { foldersQuery } from "@/folders/queries"
import { markOfAuthor } from "@/lib/author"
import { couldNotLoad } from "@/lib/copy"
import { runLink } from "@/lib/links"
import { cn } from "@/lib/utils"
import { useModelCatalogue } from "@/observebase/queries"
import { usersQuery } from "@/users/queries"
import { teamsQuery } from "@/users/teams"
import { uniqueById } from "@/lib/unique-by-id"

import {
  customAgentProblems,
  customAgentVersionsQuery,
  useRevertCustomAgent,
  type CustomAgent,
  type CustomAgentVersion,
} from "./queries"
import { versionRows, type Names, type VersionRow } from "./version-rows"

const markClass = {
  "+": "text-status-ok",
  "-": "text-status-critical",
  "~": "text-primary",
} as const

function actorName(actor: CustomAgentVersion["actor"]): string {
  return actor.name !== "" ? actor.name : "Someone no longer here"
}

const howText = {
  asked_observer: "asked Observer",
  edited: "edited by hand",
} as const

function howWords(
  version: Pick<CustomAgentVersion, "how" | "restored_from">
): string | null {
  if (version.restored_from !== null) {
    return `restored version ${String(version.restored_from)}`
  }
  return version.how === null ? null : howText[version.how]
}

function useNames(versions: readonly CustomAgentVersion[]): Names {
  const needsUsers = versions.some(
    (version) =>
      (version.before?.tell_user_ids.length ?? 0) +
        (version.before?.tell_team_ids.length ?? 0) +
        version.after.tell_user_ids.length +
        version.after.tell_team_ids.length >
      0
  )
  const datasources = useQuery(datasourcesQuery()).data
  const folders = useQuery(foldersQuery()).data
  const users = useQuery({ ...usersQuery(), enabled: needsUsers }).data
  const teams = useQuery({ ...teamsQuery(), enabled: needsUsers }).data
  const models = useModelCatalogue().data?.models ?? []
  return {
    datasource: (uid) => datasources?.find((d) => d.uid === uid)?.name ?? uid,
    folder: (id) => folders?.find((f) => f.id === id)?.title ?? id,
    user: (id) => users?.find((u) => u.id === id)?.name ?? "Unavailable",
    team: (id) => teams?.find((t) => t.id === id)?.name ?? "Unavailable",
    models,
  }
}

function Entry({
  title,
  current,
  name,
  markKind,
  markId,
  at,
  how,
  runId,
  rows,
  onRestore,
}: {
  title: string
  current: boolean
  name: string
  markKind: "user" | "service_account"
  markId: string
  at: string
  how: string | null
  runId: CustomAgentVersion["run_id"]
  rows: readonly VersionRow[]
  onRestore?: (() => void) | undefined
}) {
  return (
    <li className="relative pb-[18px] pl-[18px]">
      <span
        aria-hidden="true"
        className={cn(
          "absolute top-1 -left-[5px] size-[9px] rounded-full",
          current ? "bg-primary" : "bg-border"
        )}
      />
      <div className="mb-1 flex items-center gap-2">
        <span className="text-13 font-semibold">{title}</span>
        {current ? <Badge variant="ok">Current</Badge> : null}
        <span className="ml-auto text-xs text-muted-foreground">
          <RelativeTime iso={at} />
        </span>
      </div>
      <div className="mb-1.5 flex items-center gap-1.5 text-xs text-muted-foreground">
        <AuthorMark
          mark={markOfAuthor({ kind: markKind, id: markId, name })}
          size={20}
        />
        <span className="min-w-0 wrap-anywhere">
          {how === null ? name : `${name} · ${how}`}
        </span>
        {onRestore === undefined ? null : (
          <Button
            variant="ghost"
            size="sm"
            className="ml-auto h-6 px-1.5 text-xs"
            onClick={onRestore}
          >
            Restore
          </Button>
        )}
        {runId === null ? null : (
          <Link
            {...runLink(runId)}
            className="rounded-chip text-muted-foreground outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring"
          >
            Open run
          </Link>
        )}
      </div>
      {rows.map((row) => (
        <div
          key={`${row.mark}:${row.text}`}
          className="grid grid-cols-[14px_minmax(0,1fr)] gap-1.5 text-13/normal"
        >
          <span
            aria-hidden="true"
            className={cn("font-mono font-semibold", markClass[row.mark])}
          >
            {row.mark}
          </span>
          <span className="wrap-anywhere">{row.text}</span>
        </div>
      ))}
    </li>
  )
}

function HistoryBody({ agent }: { agent: CustomAgent }) {
  const query = useInfiniteQuery(customAgentVersionsQuery(agent.id))
  const versions = uniqueById(query.data?.pages, (page) =>
    page.versions.map((version) => ({
      ...version,
      id: String(version.version),
    }))
  )
  const names = useNames(versions)
  const revert = useRevertCustomAgent()
  const mayRestore =
    agent.allowed_actions.includes("update") && agent.protocol !== "a2a"
  if (query.data === undefined) {
    if (query.isError) {
      return (
        <LoadProblem
          title={couldNotLoad("the history")}
          detail={loadProblemText(query.error)}
          retrying={query.isFetching}
          onRetry={() => void query.refetch()}
        />
      )
    }
    return <Skeleton aria-busy="true" className="h-24 rounded-card" />
  }
  return (
    <>
      <ol
        aria-label="Versions"
        className="ml-1 flex flex-col border-l border-border"
      >
        {versions.map((version) => (
          <Entry
            key={version.version}
            title={`Version ${version.version}`}
            current={version.version === agent.version}
            name={actorName(version.actor)}
            markKind={
              version.actor.kind === "service_account"
                ? "service_account"
                : "user"
            }
            markId={version.actor.id}
            at={version.at}
            how={howWords(version)}
            runId={version.run_id}
            rows={
              version.before === null
                ? [{ mark: "+", text: "Created" }]
                : versionRows(version.before, version.after, names)
            }
            onRestore={
              mayRestore && version.version !== agent.version
                ? () =>
                    revert.mutate(
                      { id: agent.id, version: version.version },
                      {
                        onError: (error) =>
                          toast.error(problemText(error, customAgentProblems)),
                      }
                    )
                : undefined
            }
          />
        ))}
      </ol>
      {query.hasNextPage ? (
        <div>
          <Button
            variant="outline"
            size="sm"
            disabled={query.isFetchingNextPage}
            focusableWhenDisabled
            onClick={() => void query.fetchNextPage()}
          >
            Show more
          </Button>
        </div>
      ) : null}
    </>
  )
}

export function AgentHistory({ agent }: { agent: CustomAgent }) {
  return (
    <section aria-labelledby="agent-history" className="flex flex-col gap-3">
      <h2 id="agent-history" className="text-sm font-semibold">
        History
      </h2>
      <HistoryBody agent={agent} />
    </section>
  )
}
