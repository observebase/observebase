import type { RefObject } from "react"
import { useQuery } from "@tanstack/react-query"

import { loadProblemText } from "@/api/errors"
import { ButtonPager } from "@/components/button-pager"
import { LoadProblem } from "@/components/load-problem"
import { RelativeTime, useNow } from "@/components/relative-time"
import { StatusLabel } from "@/components/status-label"
import { DataGrid, type DataGridColumn } from "@/components/data-grid/data-grid"
import { Button } from "@/components/ui/button"
import { Skeleton } from "@/components/ui/skeleton"
import { couldNotLoad } from "@/lib/copy"
import { roleLabels } from "@/lib/roles"
import { useButtonPaging } from "@/components/use-button-paging"
import { usersQuery } from "@/users/queries"

import { canRenameKey, canRevokeKey, expiryState } from "./key-status"
import { type ServiceAccount, type ServiceAccountKey } from "./queries"
import { RenameKeyButton } from "./rename-key-button"
import { RevokeKeyButton } from "./revoke-key-button"
import { useAllKeys } from "./use-all-keys"

function keyRowId(row: KeyRow): string {
  return row.key.id
}

type Props = {
  onCreate: () => void
  revokeFocus: RefObject<HTMLElement | null>
}

function problemDetail(error: unknown): string {
  return error === null ? "Trying again." : loadProblemText(error)
}

type KeyRow = { key: ServiceAccountKey; account: ServiceAccount }

type KeyColumnContext = {
  now: number
  usersPending: boolean
  createdBy: (id: string | null, provisioned: boolean) => string
  revokeFocus: RefObject<HTMLElement | null>
}

const roleShownFrom = 640
const lastUsedShownFrom = 938
const createdByShownFrom = 818

function keyColumns({
  now,
  usersPending,
  createdBy,
  revokeFocus,
}: KeyColumnContext): DataGridColumn<KeyRow>[] {
  return [
    {
      id: "name",
      header: "Name",
      minWidth: 160,
      autoHeight: true,
      cell: ({ key, account }) => (
        <div className="py-2">
          <div className="font-medium wrap-anywhere">{key.name}</div>
          <div className="text-xs text-muted-foreground">
            {account.name}
            {account.provisioned ? " - from file" : null}
          </div>
        </div>
      ),
    },
    {
      id: "key",
      header: "Key",
      minWidth: 140,
      cell: ({ key }) => (
        <span className="font-mono text-xs">{key.display_prefix}…</span>
      ),
    },
    {
      id: "role",
      header: "Role",
      width: 110,
      hideBelow: roleShownFrom,
      cell: ({ account }) => (
        <span className="text-muted-foreground">
          {roleLabels[account.role]}
        </span>
      ),
    },
    {
      id: "createdBy",
      header: "Created by",
      minWidth: 130,
      hideBelow: createdByShownFrom,
      cell: ({ key, account }) =>
        usersPending && !account.provisioned ? (
          <Skeleton className="h-4 w-16" />
        ) : (
          <span className="truncate text-muted-foreground">
            {createdBy(key.created_by, account.provisioned)}
          </span>
        ),
    },
    {
      id: "lastUsed",
      header: "Last used",
      width: 120,
      hideBelow: lastUsedShownFrom,
      cell: ({ key }) => (
        <span className="text-muted-foreground">
          <RelativeTime iso={key.last_used_at} fallback="Never" />
        </span>
      ),
    },
    {
      id: "expires",
      header: "Expires",
      status: true,
      width: 160,
      cell: ({ key }) => {
        const state = expiryState(key, now)
        return <StatusLabel tone={state.tone}>{state.text}</StatusLabel>
      },
    },
    {
      id: "actions",
      header: "Actions",
      action: true,
      align: "right",
      width: 190,
      cell: ({ key, account }) => (
        <span className="inline-flex items-center justify-end gap-2">
          {canRenameKey(key, account) ? (
            <RenameKeyButton account={account} serviceKey={key} />
          ) : null}
          {canRevokeKey(key, account) ? (
            <RevokeKeyButton
              account={account}
              serviceKey={key}
              finalFocus={revokeFocus}
            />
          ) : null}
        </span>
      ),
    },
  ]
}

export function KeysTable({ onCreate, revokeFocus }: Props) {
  const now = useNow()
  const keys = useAllKeys()
  const paging = useButtonPaging()
  const users = useQuery(usersQuery())

  if (keys.status === "pending") {
    return (
      <div className="flex flex-col gap-3" aria-busy="true">
        {[0, 1, 2].map((index) => (
          <Skeleton key={index} className="h-10 w-full" />
        ))}
      </div>
    )
  }

  if (keys.status === "error") {
    return (
      <LoadProblem
        title={couldNotLoad("API keys")}
        detail={problemDetail(keys.error)}
        retrying={keys.fetching}
        onRetry={keys.refetch}
      />
    )
  }

  const problem =
    keys.failedAccounts.length > 0 ? (
      <div className="mb-3">
        <LoadProblem
          title={couldNotLoad("some API keys")}
          detail={`${couldNotLoad(`keys for ${keys.failedAccounts.map((account) => account.name).join(", ")}`)}. ${problemDetail(keys.error)}`}
          retrying={keys.fetching}
          onRetry={keys.refetch}
        />
      </div>
    ) : null

  if (keys.rows.length === 0 && problem !== null) return problem

  if (keys.rows.length === 0) {
    return (
      <div className="flex flex-col items-center gap-3 rounded-card border px-4 py-10 text-center">
        <h2 className="text-sm font-semibold">No keys yet</h2>
        <Button onClick={onCreate}>Create key</Button>
      </div>
    )
  }

  const names = new Map(users.data?.map((user) => [user.id, user.name]))

  function createdBy(id: string | null, provisioned: boolean): string {
    if (provisioned) return "Service accounts file"
    if (users.isError) return "-"
    if (id === null) return "Unknown"
    return names.get(id) ?? "Unknown"
  }

  return (
    <>
      {problem}
      <DataGrid
        label="API keys"
        rows={keys.rows.slice(
          (paging.page - 1) * paging.pageSize,
          paging.page * paging.pageSize
        )}
        columns={keyColumns({
          now,
          usersPending: users.isPending,
          createdBy,
          revokeFocus,
        })}
        rowId={keyRowId}
        rowAttributes={({ key }) => ({ "data-key-id": key.id })}
        pager={
          <ButtonPager
            paging={paging}
            total={keys.rows.length}
            noun="keys"
            busy={keys.fetching || keys.loadingMore}
          />
        }
      />
      {keys.loadingMore ? (
        <Skeleton className="mt-2 h-8 w-full" aria-busy="true" />
      ) : null}
    </>
  )
}
