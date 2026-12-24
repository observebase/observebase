import { createFileRoute } from "@tanstack/react-router"

import { ManageFrame } from "../../../workspaces/manage-frame"
import { ManageWorkspacesPage } from "../../../workspaces/manage-page"
import { manageListSearch } from "../../../workspaces/manage-search"

export const Route = createFileRoute("/_signedIn/workspaces/")({
  validateSearch: manageListSearch,
  component: ManageWorkspacesRoute,
})

function ManageWorkspacesRoute() {
  const search = Route.useSearch()
  const { from } = search
  return (
    <ManageFrame from={from}>
      <ManageWorkspacesPage search={search} />
    </ManageFrame>
  )
}
