import { useId, useState, type ReactNode } from "react"
import { useQuery } from "@tanstack/react-query"
import { Link } from "@tanstack/react-router"

import { api } from "@/api/client"
import { loadProblemText, unwrap } from "@/api/errors"
import { observationKeys } from "@/api/keys"
import { LoadProblem } from "@/components/load-problem"
import { RelativeTime } from "@/components/relative-time"
import { StatusLabel } from "@/components/status-label"
import { Button } from "@/components/ui/button"
import { couldNotLoad } from "@/lib/copy"
import { actorText } from "@/lib/author"
import { formatDateTime } from "@/lib/time"

import {
  catchUp,
  kindText,
  outcomeText,
  type CatchUp,
  type TimelineEntry,
} from "./catch-up"
import type { Observation } from "./queries"

const pageSize = 200
const maxPages = 5
const refreshMs = 30_000
const shownAtFirst = 5
const maxFiringShown = 3

function useTimeline(observation: Observation) {
  return useQuery({
    queryKey: observationKeys.timeline(observation.id),
    queryFn: async ({ signal }) => {
      const entries: TimelineEntry[] = []
      let cursor: string | undefined
      for (let page = 0; page < maxPages; page++) {
        const body = await api
          .GET("/observations/{id}/timeline", {
            params: {
              path: { id: observation.id },
              query: {
                limit: pageSize,
                ...(cursor === undefined ? {} : { cursor }),
              },
            },
            signal,
          })
          .then(unwrap)
        entries.push(...body.entries)
        if (body.next_cursor === null) return { entries, cut: false }
        cursor = body.next_cursor
      }
      return { entries, cut: true }
    },
    refetchInterval: observation.state === "open" ? refreshMs : false,
  })
}

export function ObservationTimeline({
  observation,
  onShowBlock,
}: {
  observation: Observation
  onShowBlock: (blockId: string) => void
}) {
  const headingId = useId()
  const listId = useId()
  const query = useTimeline(observation)
  const [all, setAll] = useState(false)
  if (query.data === undefined) {
    return query.isError ? (
      <LoadProblem
        title={couldNotLoad("the timeline")}
        detail={loadProblemText(query.error)}
        retrying={query.isFetching}
        onRetry={() => void query.refetch()}
      />
    ) : null
  }
  const { entries, cut } = query.data
  const summary = catchUp(entries)
  if (summary === null && !cut) return null
  const blockOf = (entry: TimelineEntry) =>
    entry.kind === "finding" && entry.run_id !== null
      ? observation.blocks?.find((block) => block.run_id === entry.run_id)?.id
      : undefined
  const shown = all ? entries : entries.slice(0, shownAtFirst)
  const text = (entry: TimelineEntry) => (
    <EntryText
      entry={entry}
      blockId={blockOf(entry)}
      onShowBlock={onShowBlock}
    />
  )
  return (
    <section aria-labelledby={headingId} className="flex flex-col gap-4">
      <h2 id={headingId} className="text-[15px] font-semibold">
        Timeline
      </h2>
      {summary === null ? null : (
        <Summary summary={summary} cut={cut} text={text} />
      )}
      <ol
        id={listId}
        aria-label="Entries, the latest first"
        className="flex flex-col gap-3 border-l pl-4"
      >
        {shown.map((entry) => (
          <li key={entry.id} className="flex min-w-0 flex-col gap-0.5 text-13">
            <span className="flex flex-wrap gap-x-2 text-xs text-muted-foreground">
              <time dateTime={entry.at}>{formatDateTime(entry.at)}</time>
              <span>{kindText(entry)}</span>
              {entry.actor === null ? null : (
                <span>{actorText(entry.actor)}</span>
              )}
            </span>
            {entry.text === "" ? null : text(entry)}
          </li>
        ))}
      </ol>
      {all && cut ? (
        <p className="text-xs text-muted-foreground">
          Only the latest {entries.length} entries are shown.
        </p>
      ) : null}
      {entries.length > shownAtFirst ? (
        <Button
          variant="outline"
          size="sm"
          className="self-start narrow:min-h-11"
          aria-expanded={all}
          aria-controls={listId}
          onClick={() => setAll(!all)}
        >
          {all ? "Show fewer entries" : `Show all ${entries.length} entries`}
        </Button>
      ) : null}
    </section>
  )
}

function EntryText({
  entry,
  blockId,
  onShowBlock,
}: {
  entry: TimelineEntry
  blockId: string | undefined
  onShowBlock: (blockId: string) => void
}) {
  const linkClass = "text-left wrap-anywhere underline underline-offset-4"
  const isAlert =
    entry.kind === "alert_opened" || entry.kind === "alert_resolved"
  if (isAlert && entry.alert_id !== null) {
    return (
      <Link
        to="/alerts/$alertId"
        params={{ alertId: entry.alert_id }}
        className={linkClass}
      >
        {entry.text}
      </Link>
    )
  }
  if (blockId !== undefined) {
    return (
      <button
        type="button"
        className={linkClass}
        onClick={() => onShowBlock(blockId)}
      >
        {entry.text}
      </button>
    )
  }
  return <span className="wrap-anywhere">{entry.text}</span>
}

type SummaryProps = {
  summary: CatchUp
  cut: boolean
  text: (entry: TimelineEntry) => ReactNode
}

function firingText(firing: number, resolved: number, cut: boolean): string {
  if (cut) return `At least ${firing} firing`
  if (resolved === 0) return `${firing} firing`
  return `${firing} firing, ${resolved} resolved`
}

function AlertsState({ summary, cut, text }: SummaryProps) {
  const { firing, resolved, lastResolved } = summary
  if (firing.length > 0) {
    return (
      <>
        <StatusLabel
          tone={
            firing.some((entry) => entry.severity === "critical")
              ? "critical"
              : "warning"
          }
        >
          {firingText(firing.length, resolved, cut)}
        </StatusLabel>
        {firing.slice(0, maxFiringShown).map((entry) => (
          <span key={entry.id}>
            {text(entry)}, <RelativeTime iso={entry.at} />
          </span>
        ))}
        {firing.length > maxFiringShown ? (
          <span>and {firing.length - maxFiringShown} more</span>
        ) : null}
      </>
    )
  }
  if (cut) return "Not known, because older entries are left out"
  return (
    <StatusLabel tone="ok">
      <span>
        {resolved === 1 ? "Resolved" : "All resolved"},{" "}
        <RelativeTime iso={lastResolved?.at ?? null} />
      </span>
    </StatusLabel>
  )
}

function Summary({ summary, cut, text }: SummaryProps) {
  const { verdict, recovery, finding, deploy } = summary
  return (
    <dl
      aria-label="Where it stands"
      className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-2 text-13"
    >
      <Fact label="Alerts">
        <AlertsState summary={summary} cut={cut} text={text} />
      </Fact>
      {verdict === null ? null : (
        <Fact label="Verdict">
          <span>{outcomeText(verdict)}</span>
          {text(verdict)}
        </Fact>
      )}
      {finding === null ? null : (
        <Fact label="Latest finding">{text(finding)}</Fact>
      )}
      {deploy === null || cut ? null : (
        <Fact label="Last deploy before">
          <span>
            {text(deploy)}, <RelativeTime iso={deploy.at} />
          </span>
        </Fact>
      )}
      {recovery === null ? null : (
        <Fact label="Recovery check">
          <span>{outcomeText(recovery)}</span>
          {text(recovery)}
        </Fact>
      )}
    </dl>
  )
}

function Fact({ label, children }: { label: string; children: ReactNode }) {
  return (
    <>
      <dt className="text-muted-foreground">{label}</dt>
      <dd className="flex min-w-0 flex-col gap-1">{children}</dd>
    </>
  )
}
