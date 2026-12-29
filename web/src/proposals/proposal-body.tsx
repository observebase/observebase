import { useMemo, type ReactNode } from "react"
import { useQuery, useQueryClient } from "@tanstack/react-query"
import { Link } from "@tanstack/react-router"
import { ChevronRightIcon } from "lucide-react"

import { AuthorMark } from "@/components/author-mark"
import { BylineName } from "@/components/byline-name"
import { MoreActions } from "@/components/more-actions"
import { DropdownMenuLinkItem } from "@/components/ui/dropdown-menu"
import { PageHeader } from "@/components/page-header"
import { RelativeTime } from "@/components/relative-time"
import {
  dashboardVersionQuery,
  latestDashboardQuery,
} from "@/dashboards/queries"
import { groupChanges, panelTitles } from "@/history/diff-groups"
import { DiffGroupList } from "@/history/version-diff"
import { Skeleton } from "@/components/ui/skeleton"
import { actingLine, markOf } from "@/lib/author"
import { dashboardLink, proposalPreviewLink } from "@/lib/links"

import { ConflictChoices, type Side } from "./conflict-choices"
import {
  changeRows,
  dashboardLinkOf,
  movedOnlyKeys,
  movedText,
  previewLinkText,
  splitMoved,
  stateLine,
  type ChangeRow,
  type Picks,
} from "./proposal-view"
import type { Proposal } from "./queries"

type Props = {
  proposal: Proposal
  picks: Picks
  onPick: (key: string, side: Side) => void
  disabled?: boolean
  actions: ReactNode
  notes: ReactNode
}

function Row({
  row,
  picks,
  onPick,
  disabled,
}: {
  row: ChangeRow
  picks: Picks
  onPick: Props["onPick"]
  disabled: boolean
}) {
  return (
    <li className="flex flex-col gap-2 py-3">
      <div className="flex items-center gap-2">
        <span className="text-13 font-semibold wrap-anywhere">{row.label}</span>
        <span className="rounded-control bg-muted px-2 py-0.5 text-xs">
          {row.change}
        </span>
      </div>
      {row.conflict === null ? null : (
        <ConflictChoices
          conflict={row.conflict}
          label={row.label}
          dashboardTitle={row.dashboardTitle}
          proposalTitle={row.proposalTitle}
          value={picks[row.key]}
          disabled={disabled}
          onChange={(side) => onPick(row.key, side)}
        />
      )}
    </li>
  )
}

function MovedFold({
  count,
  children,
}: {
  count: number
  children: ReactNode
}) {
  return (
    <details className="group/disclosure">
      <summary className="flex w-fit cursor-pointer list-none items-center gap-1.5 rounded-control text-13 font-medium outline-none focus-visible:ring-2 focus-visible:ring-ring [&::-webkit-details-marker]:hidden">
        <ChevronRightIcon
          aria-hidden="true"
          className="size-3.5 flex-none text-muted-foreground group-open/disclosure:rotate-90 motion-safe:transition-transform"
        />
        {movedText(count)}
      </summary>
      <div className="pt-2">{children}</div>
    </details>
  )
}

export function ProposalBody({
  proposal,
  picks,
  onPick,
  disabled = false,
  actions,
  notes,
}: Props) {
  const queryClient = useQueryClient()
  const latest = useQuery(
    latestDashboardQuery(queryClient, proposal.dashboard_id)
  )
  const latestSpec = latest.data?.version.spec
  const rows = useMemo(
    () => changeRows(proposal, panelTitles(latestSpec)),
    [proposal, latestSpec]
  )
  const base = useQuery(
    dashboardVersionQuery(proposal.dashboard_id, proposal.base_version)
  )
  const baseSpec = base.data?.version.spec
  const titles = useMemo(
    () => ({ from: panelTitles(baseSpec), to: panelTitles(proposal.spec) }),
    [baseSpec, proposal.spec]
  )
  const moved = useMemo(() => movedOnlyKeys(rows), [rows])
  const changeList = splitMoved(rows, moved)
  const groups = useMemo(
    () => groupChanges(proposal.diff, titles),
    [proposal.diff, titles]
  )
  const groupList = splitMoved(groups, moved)
  const { actor } = proposal
  const link = dashboardLinkOf(proposal)
  const preview = previewLinkText(proposal)
  return (
    <div className="flex flex-col gap-4">
      <PageHeader
        title={proposal.title}
        actions={
          <>
            {actions}
            <MoreActions>
              {preview === null ? null : (
                <DropdownMenuLinkItem
                  render={<Link {...proposalPreviewLink(proposal.id)} />}
                >
                  {preview}
                </DropdownMenuLinkItem>
              )}
              <DropdownMenuLinkItem
                render={
                  <Link
                    {...dashboardLink(proposal.dashboard_id)}
                    search={
                      link.version === null ? {} : { version: link.version }
                    }
                  />
                }
              >
                {link.label}
              </DropdownMenuLinkItem>
            </MoreActions>
          </>
        }
      />
      <div className="flex flex-col gap-1.5">
        <div className="flex items-center gap-2 text-13">
          <AuthorMark mark={markOf(actor)} size={24} />
          <BylineName
            name={actor.label}
            acting={actingLine(actor)}
            className="font-medium"
          />
          <span className="text-muted-foreground">
            <RelativeTime iso={proposal.created_at} />
          </span>
        </div>
        <p className="text-13 text-muted-foreground">{stateLine(proposal)}</p>
        {proposal.close_reason === null ? null : (
          <p className="text-13 wrap-anywhere">
            Reason: {proposal.close_reason}
          </p>
        )}
      </div>
      {notes}
      {proposal.summary === "" ? null : (
        <p className="text-sm wrap-anywhere">{proposal.summary}</p>
      )}
      <section className="flex flex-col gap-1">
        <h2 className="text-13 font-medium">Changes</h2>
        {rows.length === 0 ? (
          <p className="text-13 text-muted-foreground">
            This proposal changes nothing on the current dashboard.
          </p>
        ) : (
          <ul className="divide-y divide-border">
            {changeList.changed.map((row) => (
              <Row
                key={row.key}
                row={row}
                picks={picks}
                onPick={onPick}
                disabled={disabled}
              />
            ))}
            {changeList.moved.length === 0 ? null : (
              <li className="py-3">
                <MovedFold count={changeList.moved.length}>
                  <ul className="divide-y divide-border">
                    {changeList.moved.map((row) => (
                      <Row
                        key={row.key}
                        row={row}
                        picks={picks}
                        onPick={onPick}
                        disabled={disabled}
                      />
                    ))}
                  </ul>
                </MovedFold>
              </li>
            )}
          </ul>
        )}
      </section>
      {groups.length === 0 ? null : (
        <section className="flex flex-col gap-2">
          <h2 className="text-13 font-medium">
            What changes from version {proposal.base_version}
          </h2>
          {base.isPending ? (
            <Skeleton aria-busy="true" className="h-24 w-full" />
          ) : (
            <>
              <DiffGroupList groups={groupList.changed} titles={titles} />
              {groupList.moved.length === 0 ? null : (
                <MovedFold count={groupList.moved.length}>
                  <DiffGroupList groups={groupList.moved} titles={titles} />
                </MovedFold>
              )}
            </>
          )}
        </section>
      )}
    </div>
  )
}
