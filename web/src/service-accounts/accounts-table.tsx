import { useId, useState, type RefObject } from "react"
import { useQuery } from "@tanstack/react-query"
import { useRouteContext } from "@tanstack/react-router"
import { LoaderCircleIcon } from "lucide-react"
import { toast } from "sonner"

import { problemText } from "@/api/errors"
import { ButtonPager } from "@/components/button-pager"
import { DataGrid, type DataGridColumn } from "@/components/data-grid/data-grid"
import { Alert, AlertDescription } from "@/components/ui/alert"
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog"
import { Button } from "@/components/ui/button"
import { roleLabels, type PrincipalRole } from "@/lib/roles"
import { useButtonPaging } from "@/components/use-button-paging"

import {
  deleteAccountProblems,
  deleteAccountText,
  liveKeyCounts,
  useDeleteServiceAccount,
} from "./delete-account"
import { serviceAccountsPageQuery, type ServiceAccount } from "./queries"
import { managedBySuperusers } from "./reach"
import { useAllKeys } from "./use-all-keys"

function accountId(account: ServiceAccount): string {
  return account.id
}

type DeleteProps = {
  account: ServiceAccount
  liveKeys: number
  finalFocus: RefObject<HTMLElement | null>
}

function DeleteAccountButton({ account, liveKeys, finalFocus }: DeleteProps) {
  const consequence = deleteAccountText(liveKeys)
  const [open, setOpen] = useState(false)
  const remove = useDeleteServiceAccount()

  function changeOpen(next: boolean) {
    if (!next && remove.isPending) return
    setOpen(next)
    if (!next) remove.reset()
  }

  function confirm() {
    remove.mutateAsync(account.id).then(
      () => {
        toast.success(`Deleted service account ${account.name}`)
        setOpen(false)
        finalFocus.current?.focus()
      },
      () => {}
    )
  }

  return (
    <>
      <Button
        variant="outline"
        size="sm"
        className="px-3 font-normal narrow:h-11"
        aria-label={`Delete service account ${account.name}`}
        onClick={() => setOpen(true)}
      >
        Delete
      </Button>
      <AlertDialog open={open} onOpenChange={changeOpen}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle className="wrap-anywhere">
              Delete service account {account.name}?
            </AlertDialogTitle>
            {consequence === null ? null : (
              <AlertDialogDescription>{consequence}</AlertDialogDescription>
            )}
          </AlertDialogHeader>
          {remove.isError ? (
            <Alert variant="destructive">
              <AlertDescription>
                {problemText(remove.error, deleteAccountProblems)}
              </AlertDescription>
            </Alert>
          ) : null}
          <AlertDialogFooter>
            <AlertDialogCancel aria-disabled={remove.isPending}>
              Cancel
            </AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={remove.isPending}
              focusableWhenDisabled
              aria-busy={remove.isPending}
              onClick={confirm}
            >
              {remove.isPending ? (
                <LoaderCircleIcon
                  aria-hidden="true"
                  className="motion-safe:animate-spin"
                />
              ) : null}
              Delete account
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  )
}

function accountColumns(
  live: ReadonlyMap<string, number>,
  deleteFocus: RefObject<HTMLElement | null>,
  viewerRole: PrincipalRole
): DataGridColumn<ServiceAccount>[] {
  return [
    {
      id: "name",
      header: "Name",
      minWidth: 180,
      flex: 2,
      autoHeight: true,
      cell: (account) => (
        <div className="py-2">
          <div className="font-medium wrap-anywhere">{account.name}</div>
          {account.description === "" ? null : (
            <div className="text-xs wrap-anywhere text-muted-foreground">
              {account.description}
            </div>
          )}
        </div>
      ),
    },
    {
      id: "role",
      header: "Role",
      width: 90,
      cell: (account) => (
        <span className="text-muted-foreground">
          {roleLabels[account.role]}
        </span>
      ),
    },
    {
      id: "workingKeys",
      header: "Working keys",
      width: 120,
      cell: (account) => (
        <span className="text-muted-foreground">
          {live.get(account.id) ?? 0}
        </span>
      ),
    },
    {
      id: "actions",
      header: "Actions",
      action: true,
      align: "right",
      width: 220,
      cell: (account) =>
        account.provisioned ? (
          <span className="text-xs text-muted-foreground">
            From the service-accounts file
          </span>
        ) : managedBySuperusers(account, viewerRole) ? (
          <span className="text-xs text-muted-foreground">
            Managed by Superusers
          </span>
        ) : (
          <DeleteAccountButton
            account={account}
            liveKeys={live.get(account.id) ?? 0}
            finalFocus={deleteFocus}
          />
        ),
    },
  ]
}

export function AccountsTable({
  deleteFocus,
}: {
  deleteFocus: RefObject<HTMLElement | null>
}) {
  const headingId = useId()
  const { principal } = useRouteContext({ from: "/_authed" })
  const keys = useAllKeys()
  const paging = useButtonPaging()
  const accounts = useQuery(
    serviceAccountsPageQuery(paging.page, paging.pageSize)
  )

  if (
    keys.status !== "success" ||
    accounts.data === undefined ||
    accounts.data.total_count === 0
  ) {
    return null
  }

  const live = liveKeyCounts(keys.rows.map((row) => row.key))

  return (
    <section aria-labelledby={headingId} className="mt-6 flex flex-col gap-2">
      <h2 id={headingId} className="text-sm font-semibold">
        Service accounts
      </h2>
      <DataGrid
        label="Service accounts"
        rows={accounts.data.items}
        columns={accountColumns(live, deleteFocus, principal.role)}
        rowId={accountId}
        rowAttributes={(account) => ({ "data-account-id": account.id })}
        pager={
          <ButtonPager
            paging={paging}
            total={accounts.data.total_count}
            noun="service accounts"
            busy={accounts.isFetching}
          />
        }
      />
    </section>
  )
}
