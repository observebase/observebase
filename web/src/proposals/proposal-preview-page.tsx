import { useMemo } from "react"
import { useQuery } from "@tanstack/react-query"
import { Link } from "@tanstack/react-router"

import { ApiError, loadProblemText } from "@/api/errors"
import { LoadProblem } from "@/components/load-problem"
import { PageHeader } from "@/components/page-header"
import { Skeleton } from "@/components/ui/skeleton"
import type { VariableSource } from "@/dashboards/panel-source"
import { asDashboardSpec } from "@/dashboards/queries"
import { ReadOnlyGrid } from "@/dashboards/read-only-grid"
import { couldNotLoad } from "@/lib/copy"
import { useDocumentTitle } from "@/lib/document-title"
import { dashboardLink, proposalLink } from "@/lib/links"

import { ProposalNotFound } from "./proposal-page"
import {
  dashboardLinkOf,
  previewedPanelIds,
  previewNote,
} from "./proposal-view"
import { proposalQuery, type Proposal } from "./queries"

const linkClass =
  "w-fit rounded-control text-13 underline underline-offset-4 outline-none focus-visible:ring-2 focus-visible:ring-ring"

function LoadedPreview({ proposal }: { proposal: Proposal }) {
  useDocumentTitle(`${proposal.title} - Preview - Observebase`)
  const spec = useMemo(() => asDashboardSpec(proposal.spec), [proposal.spec])
  const source = useMemo<VariableSource>(
    () => ({
      kind: "proposal",
      proposalId: proposal.id,
      revision: proposal.revision,
    }),
    [proposal.id, proposal.revision]
  )
  const highlighted = useMemo(() => previewedPanelIds(proposal), [proposal])
  const link = dashboardLinkOf(proposal)
  const note = previewNote(proposal)
  return (
    <div className="flex min-w-0 flex-col gap-4">
      <PageHeader title={proposal.title} />
      <div className="flex flex-col gap-1.5">
        {note.map((line) => (
          <p key={line} className="text-13 text-muted-foreground">
            {line}
          </p>
        ))}
        <div className="flex flex-wrap gap-x-4 gap-y-1">
          <Link {...proposalLink(proposal.id)} className={linkClass}>
            Back to the proposal
          </Link>
          <Link
            {...dashboardLink(proposal.dashboard_id)}
            search={link.version === null ? {} : { version: link.version }}
            className={linkClass}
          >
            {link.label}
          </Link>
        </div>
      </div>
      <ReadOnlyGrid
        gridId={`proposal:${proposal.id}`}
        source={source}
        spec={spec}
        highlighted={highlighted}
      />
    </div>
  )
}

export function ProposalPreviewPage({ proposalId }: { proposalId: string }) {
  const query = useQuery(proposalQuery(proposalId))
  if (query.data !== undefined) return <LoadedPreview proposal={query.data} />
  if (query.error instanceof ApiError && query.error.status === 404) {
    return <ProposalNotFound />
  }
  if (query.isError) {
    return (
      <LoadProblem
        title={couldNotLoad("this proposal")}
        detail={loadProblemText(query.error)}
        retrying={query.isFetching}
        onRetry={() => void query.refetch()}
      />
    )
  }
  return (
    <div aria-busy="true" className="flex flex-col gap-4">
      <Skeleton className="h-7 w-1/2" />
      <Skeleton className="h-64 rounded-card" />
    </div>
  )
}
