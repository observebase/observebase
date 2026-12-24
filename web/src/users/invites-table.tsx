import {
  createContext,
  useContext,
  useId,
  useRef,
  useState,
  type Dispatch,
  type SetStateAction,
} from "react"
import { useQuery } from "@tanstack/react-query"
import { LoaderCircleIcon } from "lucide-react"
import { toast } from "sonner"

import { loadProblemText, problemText } from "@/api/errors"
import { CopyButton } from "@/components/copy-button"
import { LoadProblem } from "@/components/load-problem"
import { RelativeTime } from "@/components/relative-time"
import { DataGrid, type DataGridColumn } from "@/components/data-grid/data-grid"
import { Pager } from "@/components/pager"
import { useButtonPaging } from "@/components/use-button-paging"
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
import { Skeleton } from "@/components/ui/skeleton"
import { couldNotLoad } from "@/lib/copy"
import { offsetPageState } from "@/lib/paging"
import { roleLabels, type Role } from "@/lib/roles"

import {
  invitesPageQuery,
  inviteProblems,
  useSaveInvite,
  useWithdrawInvite,
  type Invite,
} from "./invites"
import { RoleSelect } from "./role-select"

const memberInviteText =
  "Signed in already; this invite will not apply. Withdraw it."

function inviteId(invite: Invite): string {
  return invite.id
}

function InviteRole({ invite }: { invite: Invite }) {
  const save = useSaveInvite()
  const shown = save.isPending ? save.variables.role : invite.role

  function choose(role: Role) {
    if (role === invite.role) return
    save.mutate(
      { email: invite.email, role },
      {
        onSuccess: () =>
          toast.success(`${invite.email} will join as ${roleLabels[role]}`),
        onError: (error) => toast.error(problemText(error, inviteProblems)),
      }
    )
  }

  return (
    <RoleSelect
      size="sm"
      className="w-32"
      aria-label={`Role for ${invite.email}`}
      value={shown}
      disabled={save.isPending}
      onValueChange={choose}
    />
  )
}

const SetWithdrawing = createContext<Dispatch<SetStateAction<string | null>>>(
  () => {}
)

function WithdrawButton({ invite }: { invite: Invite }) {
  const [open, setOpen] = useState(false)
  const trigger = useRef<HTMLButtonElement>(null)
  const withdraw = useWithdrawInvite()
  const setWithdrawing = useContext(SetWithdrawing)
  const confirmed = useRef(false)

  function confirm() {
    confirmed.current = true
    setOpen(false)
  }

  function withdrawOnceClosed(stillOpen: boolean) {
    if (stillOpen || !confirmed.current) return
    confirmed.current = false
    setWithdrawing(invite.id)
    withdraw.mutateAsync(invite.id).then(
      () => toast.success(`Withdrew the invite for ${invite.email}`),
      (error: unknown) => {
        setWithdrawing((id) => (id === invite.id ? null : id))
        toast.error(problemText(error, inviteProblems))
      }
    )
  }

  return (
    <>
      <Button
        ref={trigger}
        data-withdraw=""
        variant="outline"
        size="sm"
        className="narrow:h-11"
        disabled={withdraw.isPending}
        focusableWhenDisabled
        aria-busy={withdraw.isPending}
        aria-label={`Withdraw the invite for ${invite.email}`}
        onClick={() => setOpen(true)}
      >
        {withdraw.isPending ? (
          <LoaderCircleIcon
            aria-hidden="true"
            className="motion-safe:animate-spin"
          />
        ) : null}
        Withdraw
      </Button>
      <AlertDialog
        open={open}
        onOpenChange={setOpen}
        onOpenChangeComplete={withdrawOnceClosed}
      >
        <AlertDialogContent finalFocus={trigger}>
          <AlertDialogHeader>
            <AlertDialogTitle>Withdraw this invite?</AlertDialogTitle>
            <AlertDialogDescription>{invite.email}</AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>Cancel</AlertDialogCancel>
            <AlertDialogAction variant="destructive" onClick={confirm}>
              Withdraw invite
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  )
}

const inviteColumns: DataGridColumn<Invite>[] = [
  {
    id: "email",
    header: "Email",
    minWidth: 200,
    autoHeight: true,
    cell: (invite) => (
      <span className="flex flex-col gap-0.5 py-2">
        <span className="font-medium wrap-anywhere">{invite.email}</span>
        {invite.member ? (
          <span className="text-xs whitespace-normal text-muted-foreground">
            {memberInviteText}
          </span>
        ) : null}
      </span>
    ),
  },
  {
    id: "role",
    header: "Role",
    width: 160,
    cell: (invite) => <InviteRole invite={invite} />,
  },
  {
    id: "invitedBy",
    header: "Invited by",
    minWidth: 120,
    cell: (invite) => (
      <span className="truncate text-muted-foreground">
        {invite.invited_by}
      </span>
    ),
  },
  {
    id: "invited",
    header: "Invited",
    width: 120,
    cell: (invite) => (
      <span className="text-muted-foreground">
        <RelativeTime iso={invite.created_at} />
      </span>
    ),
  },
  {
    id: "actions",
    header: "Actions",
    action: true,
    align: "right",
    width: 280,
    cell: (invite) => (
      <span className="inline-flex items-center justify-end gap-2">
        <CopyButton
          text={invite.sign_in_url}
          label={`Copy the sign-in link for ${invite.email}`}
          variant="outline"
          size="sm"
          className="narrow:h-11"
        >
          Copy sign-in link
        </CopyButton>
        <WithdrawButton invite={invite} />
      </span>
    ),
  },
]

export function InvitesTable() {
  const headingId = useId()
  const { page, pageSize, navigation } = useButtonPaging()
  const query = useQuery(invitesPageQuery(page, pageSize))
  const [withdrawing, setWithdrawing] = useState<string | null>(null)

  if (query.isPending) {
    return <Skeleton className="mb-6 h-10 w-full" aria-busy="true" />
  }

  if (query.data === undefined) {
    return (
      <div className="mb-6">
        <LoadProblem
          title={couldNotLoad("pending invites")}
          detail={loadProblemText(query.error)}
          retrying={query.isFetching}
          onRetry={() => void query.refetch()}
        />
      </div>
    )
  }

  const total = query.data.total_count
  if (total === 0) return null

  return (
    <section aria-labelledby={headingId} className="mb-6 flex flex-col gap-2">
      <h2 id={headingId} className="text-sm font-semibold">
        Pending invites
      </h2>
      <SetWithdrawing value={setWithdrawing}>
        <DataGrid
          label="Pending invites"
          rows={query.data.invites}
          columns={inviteColumns}
          rowId={inviteId}
          rowAttributes={(invite) => ({ "data-invite-id": invite.id })}
          focusAfterRemoving={
            withdrawing === null
              ? null
              : { rowId: withdrawing, control: "[data-withdraw]" }
          }
          pager={
            <Pager
              state={offsetPageState({ page, pageSize, total })}
              noun="pending invites"
              qualifier=""
              busy={query.isFetching}
              navigation={navigation}
            />
          }
        />
      </SetWithdrawing>
    </section>
  )
}
