import {
  useId,
  useRef,
  useState,
  type RefObject,
  type SubmitEvent,
} from "react"
import { useQuery } from "@tanstack/react-query"
import { LoaderCircleIcon, PlusIcon, XIcon } from "lucide-react"
import { toast } from "sonner"

import { loadProblemText, problemText } from "@/api/errors"
import { ButtonPager } from "@/components/button-pager"
import { LoadProblem } from "@/components/load-problem"
import { DataGrid, type DataGridColumn } from "@/components/data-grid/data-grid"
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
import { Button } from "@/components/ui/button"
import {
  Combobox,
  ComboboxContent,
  ComboboxEmpty,
  ComboboxInput,
  ComboboxItem,
  ComboboxList,
  ComboboxTrigger,
} from "@/components/ui/combobox"
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog"
import {
  FieldError,
  focusFirstInvalid,
  invalidProps,
} from "@/components/ui/field-error"
import { Input } from "@/components/ui/input"
import { Label } from "@/components/ui/label"
import { Skeleton } from "@/components/ui/skeleton"
import { useButtonPaging } from "@/components/use-button-paging"
import { couldNotLoad } from "@/lib/copy"

import { usersQuery, type User } from "./queries"
import {
  candidatesFor,
  teamNameProblem,
  teamProblems,
  teamsPageQuery,
  useCreateTeam,
  useDeleteTeam,
  useRenameTeam,
  useTeamMember,
  type Team,
} from "./teams"

function teamId(team: Team): string {
  return team.id
}

function userLabel(user: { name: string; email: string }): string {
  return user.name === "" ? user.email : user.name
}

type TeamNameFormProps = {
  title: string
  action: string
  current: string
  pending: boolean
  onClose: () => void
  onSave: (name: string, fail: (problem: string) => void) => void
}

function TeamNameForm({
  title,
  action,
  current,
  pending,
  onClose,
  onSave,
}: TeamNameFormProps) {
  const inputId = useId()
  const problemId = useId()
  const [name, setName] = useState(current)
  const [problem, setProblem] = useState<string | null>(null)

  function submit(event: SubmitEvent) {
    event.preventDefault()
    if (pending) return
    const found = teamNameProblem(name)
    setProblem(found)
    if (found !== null) {
      focusFirstInvalid(event.currentTarget)
      return
    }
    onSave(name, setProblem)
  }

  return (
    <form noValidate onSubmit={submit} className="grid gap-4">
      <DialogHeader>
        <DialogTitle className="wrap-anywhere">{title}</DialogTitle>
      </DialogHeader>
      <div className="flex flex-col gap-1.5">
        <Label htmlFor={inputId}>Name</Label>
        <Input
          id={inputId}
          autoComplete="off"
          maxLength={100}
          className="narrow:h-11"
          value={name}
          {...invalidProps(problemId, problem)}
          onChange={(event) => {
            setName(event.target.value)
            setProblem(null)
          }}
        />
        <div className="min-h-4">
          {problem === null ? null : (
            <FieldError id={problemId}>{problem}</FieldError>
          )}
        </div>
      </div>
      <DialogFooter>
        <Button
          type="button"
          variant="outline"
          disabled={pending}
          onClick={onClose}
        >
          Cancel
        </Button>
        <Button type="submit" aria-busy={pending}>
          {pending ? (
            <LoaderCircleIcon
              aria-hidden="true"
              className="motion-safe:animate-spin"
            />
          ) : null}
          {action}
        </Button>
      </DialogFooter>
    </form>
  )
}

function TeamNameDialog({
  open,
  finalFocus,
  ...form
}: TeamNameFormProps & {
  open: boolean
  finalFocus: RefObject<HTMLButtonElement | null>
}) {
  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next && !form.pending) form.onClose()
      }}
    >
      <DialogContent finalFocus={finalFocus}>
        <TeamNameForm {...form} />
      </DialogContent>
    </Dialog>
  )
}

function NewTeamButton() {
  const trigger = useRef<HTMLButtonElement>(null)
  const create = useCreateTeam()
  const [open, setOpen] = useState(false)

  return (
    <>
      <Button ref={trigger} variant="outline" onClick={() => setOpen(true)}>
        <PlusIcon aria-hidden="true" />
        New user group
      </Button>
      <TeamNameDialog
        open={open}
        title="New user group"
        action="Create user group"
        current=""
        pending={create.isPending}
        finalFocus={trigger}
        onClose={() => {
          setOpen(false)
          create.reset()
        }}
        onSave={(name, fail) =>
          create.mutate(name, {
            onSuccess: (team) => {
              toast.success(`Created user group ${team.name}`)
              setOpen(false)
              create.reset()
            },
            onError: (error) => fail(problemText(error, teamProblems)),
          })
        }
      />
    </>
  )
}

function RenameTeamButton({ team }: { team: Team }) {
  const trigger = useRef<HTMLButtonElement>(null)
  const rename = useRenameTeam()
  const [open, setOpen] = useState(false)

  function close() {
    setOpen(false)
    rename.reset()
  }

  return (
    <>
      <Button
        ref={trigger}
        variant="outline"
        size="sm"
        className="narrow:h-11"
        aria-label={`Rename user group ${team.name}`}
        onClick={() => setOpen(true)}
      >
        Rename
      </Button>
      <TeamNameDialog
        open={open}
        title={`Rename user group ${team.name}`}
        action="Rename user group"
        current={team.name}
        pending={rename.isPending}
        finalFocus={trigger}
        onClose={close}
        onSave={(name, fail) => {
          if (name.trim() === team.name) {
            close()
            return
          }
          rename.mutate(
            { id: team.id, name },
            {
              onSuccess: (renamed) => {
                toast.success(`Renamed user group to ${renamed.name}`)
                close()
              },
              onError: (error) => fail(problemText(error, teamProblems)),
            }
          )
        }}
      />
    </>
  )
}

function AddMember({ team, users }: { team: Team; users: readonly User[] }) {
  const member = useTeamMember()
  const [query, setQuery] = useState("")
  const options = candidatesFor(team, users)

  function add(user: User) {
    member.mutate(
      { team: team.id, user: user.id, add: true },
      {
        onSuccess: () =>
          toast.success(`Added ${userLabel(user)} to ${team.name}`),
        onError: (error) => toast.error(problemText(error, teamProblems)),
      }
    )
  }

  return (
    <Combobox<User>
      items={options}
      value={null}
      inputValue={query}
      disabled={member.isPending || options.length === 0}
      itemToStringLabel={(user) => `${userLabel(user)} ${user.email}`}
      onOpenChange={(next) => {
        if (!next) setQuery("")
      }}
      onInputValueChange={(text, details) =>
        setQuery(details.reason === "item-press" ? "" : text)
      }
      onValueChange={(next) => {
        if (next !== null) add(next)
      }}
    >
      <ComboboxTrigger
        aria-label={`Add a user to ${team.name}`}
        className="[&>svg:last-child]:hidden"
        render={<Button variant="outline" size="sm" className="narrow:h-11" />}
      >
        Add user
      </ComboboxTrigger>
      <ComboboxContent className="min-w-64">
        <ComboboxInput
          aria-label="Search users"
          placeholder="Search users"
          showTrigger={false}
        />
        <ComboboxEmpty>No one found</ComboboxEmpty>
        <ComboboxList>
          {(user: User) => (
            <ComboboxItem key={user.id} value={user}>
              <span className="truncate">{userLabel(user)}</span>
              <span className="ml-auto truncate text-xs text-muted-foreground">
                {user.email}
              </span>
            </ComboboxItem>
          )}
        </ComboboxList>
      </ComboboxContent>
    </Combobox>
  )
}

function Members({ team }: { team: Team }) {
  const member = useTeamMember()
  if (team.members.length === 0) {
    return <span className="text-muted-foreground">No members yet</span>
  }
  return (
    <ul className="flex flex-wrap gap-1.5">
      {team.members.map((user) => (
        <li
          key={user.id}
          className="inline-flex items-center gap-1 rounded-control border py-0.5 pr-0.5 pl-2 text-xs"
        >
          <span className="wrap-anywhere">{userLabel(user)}</span>
          <Button
            size="icon-xs"
            className="narrow:size-9"
            disabled={member.isPending}
            aria-label={`Remove ${userLabel(user)} from ${team.name}`}
            onClick={() => {
              void member
                .mutateAsync({ team: team.id, user: user.id, add: false })
                .then(
                  () =>
                    toast.success(
                      `Removed ${userLabel(user)} from ${team.name}`
                    ),
                  (error: unknown) =>
                    toast.error(problemText(error, teamProblems))
                )
            }}
          >
            <XIcon aria-hidden="true" />
          </Button>
        </li>
      ))}
    </ul>
  )
}

function DeleteTeamButton({ team }: { team: Team }) {
  const [open, setOpen] = useState(false)
  const remove = useDeleteTeam()

  function changeOpen(next: boolean) {
    if (!next && remove.isPending) return
    setOpen(next)
    if (!next) remove.reset()
  }

  return (
    <>
      <Button
        variant="outline"
        size="sm"
        className="narrow:h-11"
        aria-label={`Delete user group ${team.name}`}
        onClick={() => setOpen(true)}
      >
        Delete
      </Button>
      <AlertDialog open={open} onOpenChange={changeOpen}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle className="wrap-anywhere">
              Delete user group {team.name}?
            </AlertDialogTitle>
          </AlertDialogHeader>
          {remove.isError ? (
            <Alert variant="destructive">
              <AlertDescription>
                {problemText(remove.error, teamProblems)}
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
              onClick={() => {
                void remove.mutateAsync(team.id).then(
                  () => {
                    toast.success(`Deleted user group ${team.name}`)
                    setOpen(false)
                  },
                  () => {}
                )
              }}
            >
              {remove.isPending ? (
                <LoaderCircleIcon
                  aria-hidden="true"
                  className="motion-safe:animate-spin"
                />
              ) : null}
              Delete user group
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  )
}

function teamColumns(users: readonly User[]): DataGridColumn<Team>[] {
  return [
    {
      id: "team",
      header: "User group",
      minWidth: 140,
      autoHeight: true,
      cell: (team) => (
        <span className="py-2 font-medium wrap-anywhere">{team.name}</span>
      ),
    },
    {
      id: "members",
      header: "Members",
      minWidth: 240,
      flex: 2,
      autoHeight: true,
      cell: (team) => (
        <span className="py-2">
          <Members team={team} />
        </span>
      ),
    },
    {
      id: "actions",
      header: "Actions",
      action: true,
      align: "right",
      width: 340,
      cell: (team) => (
        <span className="inline-flex items-center justify-end gap-2">
          <AddMember team={team} users={users} />
          <RenameTeamButton team={team} />
          <DeleteTeamButton team={team} />
        </span>
      ),
    },
  ]
}

function TeamsBody() {
  const paging = useButtonPaging()
  const teams = useQuery(teamsPageQuery(paging.page, paging.pageSize))
  const users = useQuery(usersQuery())

  if (teams.isPending) {
    return <Skeleton className="h-10 w-full" aria-busy="true" />
  }
  if (teams.data === undefined) {
    return (
      <LoadProblem
        title={couldNotLoad("user groups")}
        detail={loadProblemText(teams.error)}
        retrying={teams.isFetching}
        onRetry={() => void teams.refetch()}
      />
    )
  }
  if (teams.data.total_count === 0) {
    return (
      <p className="rounded-card border px-4 py-6 text-center text-sm text-muted-foreground">
        No user groups yet
      </p>
    )
  }
  return (
    <DataGrid
      label="User groups"
      rows={teams.data.teams}
      columns={teamColumns(users.data ?? [])}
      rowId={teamId}
      rowAttributes={(team) => ({ "data-team-id": team.id })}
      pager={
        <ButtonPager
          paging={paging}
          total={teams.data.total_count}
          noun="user groups"
          busy={teams.isFetching}
        />
      }
    />
  )
}

export function TeamsCard() {
  const headingId = useId()
  return (
    <section aria-labelledby={headingId} className="mt-8 flex flex-col gap-2">
      <div className="flex flex-wrap items-end justify-between gap-3">
        <h2 id={headingId} className="text-sm font-semibold">
          User groups
        </h2>
        <NewTeamButton />
      </div>
      <TeamsBody />
    </section>
  )
}
