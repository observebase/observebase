import { createFileRoute } from "@tanstack/react-router"

import { pagingOf, validatePagingSearch } from "@/lib/paging"
import { ManageFrame } from "../../../workspaces/manage-frame"
import { manageSearch } from "../../../workspaces/manage-search"
import { WorkspaceMembersPage } from "../../../workspaces/members-page"

export const Route = createFileRoute("/_signedIn/workspaces/$workspaceId")({
  validateSearch: (search: Record<string, unknown>) => ({
    ...manageSearch(search),
    ...validatePagingSearch(search),
  }),
  component: WorkspaceMembersRoute,
})

function WorkspaceMembersRoute() {
  const { workspaceId } = Route.useParams()
  const search = Route.useSearch()
  const { from } = search
  const { page, pageSize } = pagingOf(search)
  return (
    <ManageFrame from={from}>
      <WorkspaceMembersPage
        key={workspaceId}
        workspaceId={workspaceId}
        from={from}
        page={page}
        pageSize={pageSize}
      />
    </ManageFrame>
  )
}
