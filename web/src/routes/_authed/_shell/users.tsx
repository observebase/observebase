import { createFileRoute, Link } from "@tanstack/react-router"

import { RoleGate } from "@/components/role-gate"
import { PageHeader } from "@/components/page-header"
import { buttonVariants } from "@/components/ui/button"
import { useDocumentTitle } from "@/lib/document-title"
import { pagingOf, validatePagingSearch, type PagingSearch } from "@/lib/paging"
import { cn } from "@/lib/utils"
import { InviteButton } from "@/users/invite-dialog"
import { InvitesTable } from "@/users/invites-table"
import { UsersTable } from "@/users/users-table"
import { useUsersLive, type UsersSort } from "@/users/queries"
import { SignInBanner } from "@/users/sign-in-banner"
import { TeamsCard } from "@/users/teams-card"

type UsersSearch = PagingSearch & { sort?: UsersSort | undefined }

export const Route = createFileRoute("/_authed/_shell/users")({
  staticData: { crumbs: [{ label: "Users" }] },
  validateSearch: (raw: Record<string, unknown>): UsersSearch => ({
    ...validatePagingSearch(raw),
    sort: raw.sort === "last_sign_in" ? raw.sort : undefined,
  }),
  component: UsersPage,
})

function UsersPage() {
  useDocumentTitle("Users - Observebase")
  const search = Route.useSearch()
  const { page, pageSize } = pagingOf(search)
  useUsersLive()
  return (
    <RoleGate min="admin">
      <PageHeader title="Users" actions={<InviteButton />} />
      <div className="mb-4">
        <SignInBanner
          action={
            <Link
              to="/settings"
              hash="sign-in"
              className={cn(
                buttonVariants({ variant: "outline" }),
                "font-normal"
              )}
            >
              Sign-in settings
            </Link>
          }
        />
      </div>
      <InvitesTable />
      <UsersTable page={page} pageSize={pageSize} sort={search.sort} />
      <TeamsCard />
    </RoleGate>
  )
}
