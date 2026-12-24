import { Link } from "@tanstack/react-router"

import { versionChangesSearch } from "@/history/search"
import { actingLine, markOf, markOfAuthor } from "@/lib/author"
import { versionActor } from "@/lib/origin"

import { boxClass, DetailsLink, EntryFrame } from "./entry-frame"
import type { TimelineEntry } from "./timeline-model"

type Props = {
  dashboardId: string
  entry: Extract<TimelineEntry, { kind: "version" }>
  back: string | undefined
}

export function VersionEntry({ dashboardId, entry, back }: Props) {
  const { version } = entry
  const n = version.version
  const actor = versionActor(version)

  return (
    <EntryFrame
      avatar={
        actor.agent ? markOf(version.actor) : markOfAuthor(version.author)
      }
      who={actor.who}
      acting={actingLine(version.actor)}
      verb={actor.verb}
      at={entry.at}
    >
      <Link
        to="/d/$dashboardId/versions"
        params={{ dashboardId }}
        search={{ ...versionChangesSearch(n), back }}
        data-version={n}
        className={`${boxClass} flex items-center justify-between gap-2.5 no-underline outline-none hover:bg-muted focus-visible:ring-2 focus-visible:ring-ring`}
      >
        <span className="min-w-0">
          <span className="font-medium">Version {n}</span>
          <span className="block text-xs wrap-anywhere text-muted-foreground">
            {version.summary.trim() === "" ? "No summary" : version.summary}
          </span>
          {entry.proposal === null ? null : (
            <span className="block text-xs wrap-anywhere text-muted-foreground">
              {`Proposed by ${entry.proposal.actor.name}, merged by ${entry.proposal.closed_by?.name ?? actor.who}`}
            </span>
          )}
        </span>
        <span className="flex-none text-xs text-muted-foreground">
          See changes
        </span>
      </Link>
      {version.agent_request_id === null ? null : (
        <DetailsLink
          requestId={version.agent_request_id}
          label={`Agent run details for version ${n}, opens in a new tab`}
        />
      )}
    </EntryFrame>
  )
}
