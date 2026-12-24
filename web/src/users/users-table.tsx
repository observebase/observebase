import { useQuery } from "@tanstack/react-query"
import { useNavigate, useRouteContext } from "@tanstack/react-router"

import { loadProblemText } from "@/api/errors"
import { AuthorMark } from "@/components/author-mark"
import { RelativeTime, useNow } from "@/components/relative-time"
import { StatusLabel } from "@/components/status-label"
import { DataGrid, type DataGridColumn } from "@/components/data-grid/data-grid"
import { LoadProblem } from "@/components/load-problem"
import { Pager } from "@/components/pager"
import { Skeleton } from "@/components/ui/skeleton"
import { userTint } from "@/lib/author"
import { couldNotLoad } from "@/lib/copy"
import { offsetPageState, pagingSearch, type PageSize } from "@/lib/paging"
import { initials } from "@/shell/initials"

import { isDeactivated } from "./user-lifecycle"
import { UserMenu } from "./user-menu"
import { usersPageQuery, type User, type UsersSort } from "./queries"
import { UserRole } from "./role-select"
import { isOnline } from "./sign-in-policy"

function userId(user: User): string {
  return user.id
}

const actionsWidth = 72
const dashboardsShownFrom = 972
const keysShownFrom = 1064

function LastSeen({
  user,
  now,
  selfId,
}: {
  user: User
  now: number
  selfId: string
}) {
  if (user.id === selfId || isOnline(user.last_seen_at, now)) {
    return <StatusLabel tone="ok">Online now</StatusLabel>
  }
  return (
    <span className="text-muted-foreground">
      <RelativeTime iso={user.last_seen_at} />
    </span>
  )
}

const signInColumn = "lastActive"

function usersColumns(
  now: number,
  selfId: string,
  sort: UsersSort | undefined
): DataGridColumn<User>[] {
  return [
    {
      id: "name",
      header: "Name",
      minWidth: 150,
      autoHeight: true,
      cell: (user) => (
        <span className="flex min-w-0 items-center gap-2.5 py-2">
          <AuthorMark
            mark={{
              kind: "person",
              text: initials(user.name, user.email),
              tint: userTint(user.id),
            }}
            size={24}
          />
          <span className="min-w-0 font-medium wrap-anywhere">{user.name}</span>
        </span>
      ),
    },
    {
      id: "email",
      header: "Email",
      minWidth: 170,
      flex: 2,
      cell: (user) => (
        <span
          className="block min-w-0 truncate text-muted-foreground"
          title={user.email}
        >
          {user.email}
        </span>
      ),
    },
    {
      id: "role",
      header: "Role",
      minWidth: 190,
      flex: 1.5,
      autoHeight: true,
      cell: (user) => (
        <div className="min-w-0 py-2">
          <UserRole user={user} />
        </div>
      ),
    },
    {
      id: "dashboards",
      header: "Dashboards",
      align: "right",
      width: 104,
      hideBelow: dashboardsShownFrom,
      cell: (user) => user.dashboard_count,
    },
    {
      id: "keys",
      header: "API keys",
      align: "right",
      width: 92,
      hideBelow: keysShownFrom,
      cell: (user) => user.key_count,
    },
    {
      id: signInColumn,
      header: sort === undefined ? "Last active" : "Last sign-in",
      sortable: true,
      minWidth: 130,
      cell: (user) =>
        isDeactivated(user) ? (
          <StatusLabel tone="none">
            Deactivated
            {user.deactivated_by !== null ? ` by ${user.deactivated_by}` : null}
          </StatusLabel>
        ) : sort === undefined ? (
          <LastSeen user={user} now={now} selfId={selfId} />
        ) : (
          <span className="text-muted-foreground">
            <RelativeTime iso={user.last_login_at} />
          </span>
        ),
    },
    {
      id: "actions",
      header: "Actions",
      action: true,
      align: "right",
      width: actionsWidth,
      cell: (user) => <UserMenu user={user} />,
    },
  ]
}

export function UsersTable({
  page,
  pageSize,
  sort,
}: {
  page: number
  pageSize: PageSize
  sort?: UsersSort | undefined
}) {
  const navigate = useNavigate()
  const query = useQuery(usersPageQuery(page, pageSize, sort))
  const now = useNow()
  const { principal } = useRouteContext({ from: "/_authed" })

  if (query.isPending) {
    return (
      <div className="flex flex-col gap-3" aria-busy="true">
        {[0, 1, 2].map((index) => (
          <Skeleton key={index} className="h-10 w-full" />
        ))}
      </div>
    )
  }

  if (query.data === undefined) {
    return (
      <LoadProblem
        title={couldNotLoad("users")}
        detail={loadProblemText(query.error)}
        retrying={query.isFetching}
        onRetry={() => void query.refetch()}
      />
    )
  }

  const total = query.data.total_count
  if (total === 0) {
    return (
      <p className="py-16 text-center text-sm text-muted-foreground">
        Nobody has signed in yet.
      </p>
    )
  }

  return (
    <DataGrid
      label="Users"
      rows={query.data.users}
      columns={usersColumns(now, principal.id, sort)}
      rowId={userId}
      sort={
        sort === undefined
          ? null
          : { key: signInColumn, direction: "ascending" }
      }
      onSort={() =>
        void navigate({
          to: "/users",
          search: {
            ...pagingSearch(1, pageSize),
            sort: sort === undefined ? "last_sign_in" : undefined,
          },
        })
      }
      rowAttributes={(user) => ({ "data-user-id": user.id })}
      pager={
        <Pager
          state={offsetPageState({ page, pageSize, total })}
          noun="users"
          qualifier=""
          busy={query.isFetching}
          navigation={{
            kind: "links",
            search: (toPage, size) => ({ ...pagingSearch(toPage, size), sort }),
          }}
        />
      }
    />
  )
}
