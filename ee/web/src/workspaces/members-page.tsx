import { useId, useRef, useState, type SubmitEvent } from "react"
import { useQuery } from "@tanstack/react-query"
import { Link } from "@tanstack/react-router"
import {
  ExternalLinkIcon,
  LoaderCircleIcon,
  LockIcon,
  UserPlusIcon,
} from "lucide-react"
import { toast } from "sonner"

import { loadProblemText, problemText } from "@/api/errors"
import { DataGrid, type DataGridColumn } from "@/components/data-grid/data-grid"
import { LoadProblem } from "@/components/load-problem"
import { Pager } from "@/components/pager"
import { RelativeTime } from "@/components/relative-time"
import { StatusLabel } from "@/components/status-label"
import { Alert, AlertDescription } from "@/components/ui/alert"
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog"
import { Badge } from "@/components/ui/badge"
import { Button, buttonVariants } from "@/components/ui/button"
import {
  Combobox,
  ComboboxContent,
  ComboboxEmpty,
  ComboboxInput,
  ComboboxItem,
  ComboboxList,
} from "@/components/ui/combobox"
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import { Label } from "@/components/ui/label"
import { Skeleton } from "@/components/ui/skeleton"
import { couldNotLoad } from "@/lib/copy"
import { useDocumentTitle } from "@/lib/document-title"
import { offsetPageState, pagingSearch, type PageSize } from "@/lib/paging"
import { roleLabels, type Role } from "@/lib/roles"
import { cn } from "@/lib/utils"
import { roleSourceHint } from "@/users/role-source"
import { RoleSelect } from "@/users/role-select"

import { isRefused, OnlyInstallSuperusers, WorkspaceState } from "./manage-page"
import {
  installUsersQuery,
  memberProblems,
  useRemoveMember,
  useSetMember,
  workspaceMembersPageQuery,
  workspaceMembersQuery,
  workspacesQuery,
  type InstallUser,
  type Workspace,
  type WorkspaceMember,
} from "./manage-queries"
import { workspaceHome } from "@/workspaces/queries"
import { WorkspaceMark } from "@/workspaces/workspace-mark"

const defaultRole: Role = "viewer"

function MemberRole({
  workspace,
  member,
}: {
  workspace: Workspace
  member: WorkspaceMember
}) {
  const setRole = useSetMember(workspace.id)
  if (
    member.role_locked ||
    member.role === "auditor" ||
    workspace.state === "deleting"
  ) {
    return (
      <span className="inline-flex min-h-7 items-center gap-1.5">
        {member.role_locked ? (
          <LockIcon aria-hidden="true" className="size-3 flex-none" />
        ) : null}
        {roleLabels[member.role]}
      </span>
    )
  }
  return (
    <RoleSelect
      size="sm"
      className="w-32"
      aria-label={`Role for ${member.name}`}
      value={setRole.isPending ? setRole.variables.role : member.role}
      disabled={setRole.isPending}
      onValueChange={(role) => {
        if (role === member.role) return
        setRole.mutate(
          { userId: member.id, role },
          {
            onSuccess: (stored) =>
              toast.success(`${member.name} is now ${roleLabels[stored.role]}`),
            onError: (error) => toast.error(problemText(error, memberProblems)),
          }
        )
      }}
    />
  )
}

function RemoveMember({
  workspace,
  member,
}: {
  workspace: Workspace
  member: WorkspaceMember
}) {
  const trigger = useRef<HTMLButtonElement>(null)
  const remove = useRemoveMember(workspace.id)
  const [open, setOpen] = useState(false)
  const [problem, setProblem] = useState<string | null>(null)
  if (member.role_locked || workspace.state === "deleting") return null

  return (
    <>
      <Button
        ref={trigger}
        variant="ghost"
        size="sm"
        className="narrow:h-11"
        aria-label={`Remove ${member.name}`}
        onClick={() => setOpen(true)}
      >
        Remove
      </Button>
      <AlertDialog
        open={open}
        onOpenChange={(next) => {
          if (next || remove.isPending) return
          setOpen(false)
          setProblem(null)
          remove.reset()
        }}
      >
        <AlertDialogContent finalFocus={trigger}>
          <AlertDialogHeader>
            <AlertDialogTitle>
              Remove {member.name} from {workspace.name}?
            </AlertDialogTitle>
          </AlertDialogHeader>
          {problem === null ? null : (
            <Alert variant="destructive">
              <AlertDescription>{problem}</AlertDescription>
            </Alert>
          )}
          <AlertDialogFooter>
            <AlertDialogCancel aria-disabled={remove.isPending}>
              Cancel
            </AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={remove.isPending}
              focusableWhenDisabled
              aria-busy={remove.isPending}
              onClick={() =>
                remove.mutate(member.id, {
                  onSuccess: () => {
                    toast.success(
                      `Removed ${member.name} from ${workspace.name}`
                    )
                    setOpen(false)
                  },
                  onError: (error) =>
                    setProblem(problemText(error, memberProblems)),
                })
              }
            >
              {remove.isPending ? (
                <LoaderCircleIcon
                  aria-hidden="true"
                  className="motion-safe:animate-spin"
                />
              ) : null}
              Remove from {workspace.name}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  )
}

function userLabel(user: InstallUser): string {
  return `${user.name} (${user.email})`
}

function AddUsersButton({ workspace }: { workspace: Workspace }) {
  const trigger = useRef<HTMLButtonElement>(null)
  const userId = useId()
  const roleId = useId()
  const add = useSetMember(workspace.id)
  const [open, setOpen] = useState(false)
  const [user, setUser] = useState<InstallUser | null>(null)
  const [role, setRole] = useState<Role>(defaultRole)
  const [problem, setProblem] = useState<string | null>(null)
  const users = useQuery({ ...installUsersQuery(), enabled: open })
  const members = useQuery({
    ...workspaceMembersQuery(workspace.id),
    enabled: open,
  })
  const memberHere = new Map(
    (members.data ?? []).map((member) => [member.id, member])
  )
  const lookupError = users.isError ? users.error : members.error

  function close() {
    setOpen(false)
    setUser(null)
    setRole(defaultRole)
    setProblem(null)
    add.reset()
  }

  function submit(event: SubmitEvent) {
    event.preventDefault()
    if (add.isPending) return
    if (user === null) {
      setProblem("Pick someone to add.")
      return
    }
    add.mutate(
      { userId: user.id, role },
      {
        onSuccess: (stored) => {
          toast.success(
            `${stored.name} is ${roleLabels[stored.role]} in ${workspace.name}`,
            stored.role_locked
              ? {
                  description: `The role is locked. ${roleSourceHint({ ...stored, role_set_by: null })}.`,
                }
              : {}
          )
          close()
        },
        onError: (error) => setProblem(problemText(error, memberProblems)),
      }
    )
  }

  return (
    <>
      <Button ref={trigger} onClick={() => setOpen(true)}>
        <UserPlusIcon aria-hidden="true" />
        Add users
      </Button>
      <Dialog
        open={open}
        onOpenChange={(next) => {
          if (next) setOpen(true)
          else if (!add.isPending) close()
        }}
      >
        <DialogContent finalFocus={trigger}>
          <form noValidate onSubmit={submit} className="grid gap-4">
            <DialogHeader>
              <DialogTitle>Add users to {workspace.name}</DialogTitle>
            </DialogHeader>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor={userId}>User</Label>
              {(users.data === undefined && users.isError) ||
              (members.data === undefined && members.isError) ? (
                <span className="text-sm text-destructive">
                  {loadProblemText(lookupError)}
                </span>
              ) : (
                <Combobox
                  items={users.data ?? []}
                  value={user}
                  itemToStringLabel={userLabel}
                  isItemEqualToValue={(a, b) => a.id === b.id}
                  onValueChange={(next) => {
                    setUser(next)
                    setProblem(null)
                  }}
                >
                  <ComboboxInput
                    id={userId}
                    placeholder={
                      users.isPending || members.isPending
                        ? "Loading users"
                        : "Search by name or email"
                    }
                    className="w-full narrow:h-11"
                  />
                  <ComboboxContent align="start">
                    <ComboboxEmpty>Nobody matches</ComboboxEmpty>
                    <ComboboxList>
                      {(candidate: InstallUser) => {
                        const here = memberHere.get(candidate.id)
                        return (
                          <ComboboxItem
                            key={candidate.id}
                            value={candidate}
                            disabled={here?.role_locked === true}
                          >
                            <span className="flex min-w-0 flex-col leading-[1.3]">
                              <span className="truncate">{candidate.name}</span>
                              <span className="truncate text-xs text-muted-foreground">
                                {candidate.email}
                                {here === undefined
                                  ? null
                                  : here.role_locked
                                    ? `, ${roleLabels[here.role]} here, locked`
                                    : `, ${roleLabels[here.role]} here`}
                              </span>
                            </span>
                          </ComboboxItem>
                        )
                      }}
                    </ComboboxList>
                  </ComboboxContent>
                </Combobox>
              )}
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor={roleId}>Role</Label>
              <RoleSelect
                id={roleId}
                className="w-full narrow:h-11"
                value={role}
                onValueChange={setRole}
              />
            </div>
            {problem === null ? null : (
              <Alert variant="destructive">
                <AlertDescription>{problem}</AlertDescription>
              </Alert>
            )}
            <DialogFooter>
              <Button
                type="button"
                variant="outline"
                disabled={add.isPending}
                onClick={close}
              >
                Cancel
              </Button>
              <Button type="submit" aria-busy={add.isPending}>
                {add.isPending ? (
                  <LoaderCircleIcon
                    aria-hidden="true"
                    className="motion-safe:animate-spin"
                  />
                ) : null}
                Add to {workspace.name}
              </Button>
            </DialogFooter>
          </form>
        </DialogContent>
      </Dialog>
    </>
  )
}

function memberColumns(
  workspace: Workspace
): DataGridColumn<WorkspaceMember>[] {
  return [
    {
      id: "name",
      header: "Name",
      minWidth: 180,
      flex: 1.5,
      autoHeight: true,
      cell: (member) => (
        <span className="flex min-w-0 flex-wrap items-center gap-x-2.5 gap-y-1 py-2">
          <span className="min-w-0 font-medium wrap-anywhere">
            {member.name}
          </span>
          {member.install_superuser ? (
            <Badge variant="accent">Superuser</Badge>
          ) : null}
          {member.state === "deactivated" ? (
            <StatusLabel tone="none">Deactivated</StatusLabel>
          ) : null}
        </span>
      ),
    },
    {
      id: "email",
      header: "Email",
      minWidth: 170,
      flex: 2,
      cell: (member) => (
        <span
          className="block min-w-0 truncate text-muted-foreground"
          title={member.email}
        >
          {member.email}
        </span>
      ),
    },
    {
      id: "role",
      header: "Role",
      minWidth: 150,
      autoHeight: true,
      cell: (member) => (
        <div className="py-2">
          <MemberRole workspace={workspace} member={member} />
        </div>
      ),
    },
    {
      id: "source",
      header: "Role from",
      minWidth: 170,
      flex: 1.5,
      cell: (member) => (
        <span className="block min-w-0 truncate text-muted-foreground">
          {roleSourceHint({ ...member, role_set_by: null })}
        </span>
      ),
    },
    {
      id: "actions",
      header: "Actions",
      action: true,
      align: "right",
      width: 110,
      cell: (member) => <RemoveMember workspace={workspace} member={member} />,
    },
  ]
}

function memberId(member: WorkspaceMember): string {
  return member.id
}

function Members({
  workspace,
  page,
  pageSize,
  from,
}: {
  workspace: Workspace
  page: number
  pageSize: PageSize
  from: string | undefined
}) {
  const query = useQuery(
    workspaceMembersPageQuery(workspace.id, page, pageSize)
  )
  const total = query.data?.total_count ?? 0
  return (
    <>
      <div className="mb-4 flex flex-wrap items-end justify-between gap-x-6 gap-y-3">
        <div className="flex min-w-0 flex-col gap-1">
          <h1 className="flex flex-wrap items-center gap-2.5 text-xl/8 font-semibold tracking-[-0.01em]">
            <WorkspaceMark name={workspace.name} size="md" />
            <span className="wrap-anywhere">{workspace.name}</span>
            <span className="text-sm font-normal">
              <WorkspaceState state={workspace.state} />
            </span>
          </h1>
          <p className="text-13 text-muted-foreground">
            /w/{workspace.slug},{" "}
            {workspace.member_count === 1
              ? "1 member"
              : `${workspace.member_count} members`}
            , created <RelativeTime iso={workspace.created_at} />
          </p>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          {workspace.state === "active" ? (
            <a
              href={workspaceHome(workspace.slug)}
              className={cn(buttonVariants({ variant: "outline" }))}
            >
              <ExternalLinkIcon aria-hidden="true" />
              Open workspace
            </a>
          ) : null}
          {workspace.state === "deleting" || query.data === undefined ? null : (
            <AddUsersButton workspace={workspace} />
          )}
        </div>
      </div>
      {query.isPending ? (
        <div className="flex flex-col gap-3" aria-busy="true">
          {[0, 1, 2].map((index) => (
            <Skeleton key={index} className="h-10 w-full" />
          ))}
        </div>
      ) : query.data === undefined ? (
        <LoadProblem
          title={couldNotLoad("the members")}
          detail={loadProblemText(query.error)}
          retrying={query.isFetching}
          onRetry={() => void query.refetch()}
        />
      ) : total === 0 ? (
        <p className="py-16 text-center text-sm text-muted-foreground">
          Nobody is a member yet.
        </p>
      ) : (
        <DataGrid
          label={`Members of ${workspace.name}`}
          rows={query.data.members}
          columns={memberColumns(workspace)}
          rowId={memberId}
          pager={
            <Pager
              state={offsetPageState({ page, pageSize, total })}
              noun="members"
              qualifier=""
              busy={query.isFetching}
              navigation={{
                kind: "links",
                search: (target, size) => ({
                  ...(from === undefined ? {} : { from }),
                  ...pagingSearch(target, size),
                }),
              }}
            />
          }
        />
      )}
    </>
  )
}

export function WorkspaceMembersPage({
  workspaceId,
  from,
  page,
  pageSize,
}: {
  workspaceId: string
  from: string | undefined
  page: number
  pageSize: PageSize
}) {
  const query = useQuery({
    ...workspacesQuery(),
    select: (workspaces) => workspaces.find((one) => one.id === workspaceId),
  })
  useDocumentTitle(
    `${query.data === undefined ? "Members" : `Members of ${query.data.name}`} - Observebase`
  )

  if (query.isPending) {
    return <Skeleton className="h-10 w-full" />
  }
  if (isRefused(query.error)) return <OnlyInstallSuperusers />
  if (query.isError) {
    return (
      <LoadProblem
        title={couldNotLoad("the workspace")}
        detail={loadProblemText(query.error)}
        retrying={query.isFetching}
        onRetry={() => void query.refetch()}
      />
    )
  }
  return (
    <>
      <nav
        aria-label="Breadcrumb"
        className="mb-2 flex h-8 items-center gap-1.5 text-13 text-muted-foreground"
      >
        <Link
          to="/workspaces"
          search={from === undefined ? {} : { from }}
          className="text-muted-foreground no-underline hover:text-foreground"
        >
          Workspaces
        </Link>
        <span aria-hidden="true">/</span>
        <span aria-current="page" className="font-medium text-foreground">
          {query.data?.name ?? "Not found"}
        </span>
      </nav>
      {query.data === undefined ? (
        <div className="flex flex-col items-center gap-2 py-24 text-center">
          <h1 className="text-xl font-semibold">Workspace not found</h1>
          <p className="text-sm text-muted-foreground">
            It may have been deleted.
          </p>
        </div>
      ) : (
        <Members
          key={query.data.id}
          workspace={query.data}
          page={page}
          pageSize={pageSize}
          from={from}
        />
      )}
    </>
  )
}
