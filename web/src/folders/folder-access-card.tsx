import { useId, useRef, useState, type SubmitEvent, type Ref } from "react"
import { useQuery } from "@tanstack/react-query"
import { useRouteContext } from "@tanstack/react-router"
import { LoaderCircleIcon, PlusIcon } from "lucide-react"
import { toast } from "sonner"

import { instanceQuery } from "@/api/instance"
import { ApiError, loadProblemText } from "@/api/errors"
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
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group"
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"
import { Skeleton } from "@/components/ui/skeleton"
import { couldNotLoad } from "@/lib/copy"
import { usersQuery } from "@/users/queries"
import { roleAtLeast, roleLabels } from "@/lib/roles"
import { cn } from "@/lib/utils"
import {
  SettingsCard,
  SettingsProblem,
  SettingsRow,
} from "@/settings/settings-card"

import { GranteeInput } from "./grantee-input"
import {
  entriesForPut,
  entryKey,
  levelLabels,
  levelOptions,
  parseGrantee,
  type Entry,
  type GrantChange,
  type Level,
} from "./grants"
import {
  folderPermissionsQuery,
  useSetFolderPermissions,
  type FolderPermissions,
} from "./queries"

const title = "Who can see this folder"

type Access = "everyone" | "listed" | "admins"

const accessLabels: Record<Access, string> = {
  everyone: "Everyone, by role",
  listed: "Only the users and groups below",
  admins: "Admins only",
}

function isAccess(value: unknown): value is Access {
  return value === "everyone" || value === "listed" || value === "admins"
}

type Confirming = "clear" | "open" | "admins"

const confirmAction: Record<Confirming, string> = {
  clear: "Remove everyone",
  open: "Open to everyone",
  admins: "Make Admins only",
}

function confirmTitle(confirming: Confirming, count: number): string {
  if (confirming === "open") return "Open this folder to everyone?"
  if (confirming === "admins") return "Make this folder Admins only?"
  return count === 1
    ? "Remove the 1 user or group?"
    : `Remove all ${count} users and groups?`
}

function usersText(count: number): string {
  return `${count} ${count === 1 ? "user" : "users"}`
}

function problemText(error: unknown, change: GrantChange | null): string {
  if (error instanceof ApiError && error.code === "unknown_user") {
    const email =
      change?.kind === "add" && "email" in change.grantee
        ? change.grantee.email
        : "This user"
    return `${email} has not signed in yet. They need to sign in once before you can add them.`
  }
  return loadProblemText(error)
}

export function FolderAccessCard({
  folderId,
  readOnly,
}: {
  folderId: string
  readOnly: boolean
}) {
  const query = useQuery(folderPermissionsQuery(folderId))

  if (query.isError && query.data === undefined) {
    return (
      <SettingsCard title={title}>
        <SettingsProblem
          title={couldNotLoad("who can see this folder")}
          detail={loadProblemText(query.error)}
          retrying={query.isFetching}
          onRetry={() => void query.refetch()}
        />
      </SettingsCard>
    )
  }
  if (query.data === undefined) {
    return (
      <SettingsCard title={title}>
        <SettingsRow label="Users and groups">
          <Skeleton className="h-4 w-32" />
        </SettingsRow>
      </SettingsCard>
    )
  }
  return (
    <AccessCard
      folderId={folderId}
      permissions={query.data}
      readOnly={readOnly}
    />
  )
}

function AccessChoice({
  access,
  mayChooseAdminsOnly,
  disabled,
  onChoose,
}: {
  access: Access
  mayChooseAdminsOnly: boolean
  disabled: boolean
  onChoose: (next: Access) => void
}) {
  const offered: Access[] = mayChooseAdminsOnly
    ? ["everyone", "listed", "admins"]
    : ["everyone", "listed"]
  return (
    <fieldset className="border-b px-4 py-3">
      <legend className="sr-only">Folder access</legend>
      <RadioGroup
        value={access}
        disabled={disabled}
        onValueChange={(next) => {
          if (isAccess(next)) onChoose(next)
        }}
      >
        {offered.map((value) => (
          <label key={value} className="flex items-start gap-2 text-13">
            <RadioGroupItem value={value} className="mt-0.5" />
            <span>{accessLabels[value]}</span>
          </label>
        ))}
      </RadioGroup>
    </fieldset>
  )
}

function ConfirmAccessDialog({
  confirming,
  count,
  problem,
  pending,
  onOpenChange,
  onConfirm,
}: {
  confirming: Confirming | null
  count: number
  problem: string | null
  pending: boolean
  onOpenChange: (open: boolean) => void
  onConfirm: (target: Confirming) => void
}) {
  const target = confirming ?? "clear"
  return (
    <AlertDialog open={confirming !== null} onOpenChange={onOpenChange}>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>{confirmTitle(target, count)}</AlertDialogTitle>
          {confirming === "clear" ? (
            <AlertDialogDescription>
              This folder then opens to everyone, by role.
            </AlertDialogDescription>
          ) : null}
        </AlertDialogHeader>
        {problem !== null ? (
          <Alert variant="destructive">
            <AlertDescription>{problem}</AlertDescription>
          </Alert>
        ) : null}
        <AlertDialogFooter>
          <AlertDialogCancel aria-disabled={pending}>Cancel</AlertDialogCancel>
          <AlertDialogAction
            variant="destructive"
            disabled={pending}
            focusableWhenDisabled
            aria-busy={pending}
            onClick={() => onConfirm(target)}
          >
            {pending ? (
              <LoaderCircleIcon
                aria-hidden="true"
                className="motion-safe:animate-spin"
              />
            ) : null}
            {confirmAction[target]}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}

function NobodyListed({ adminsOnly }: { adminsOnly: boolean }) {
  return (
    <p role="status" className="border-b px-4 py-3 text-13">
      {adminsOnly
        ? "Nobody is listed yet, so this folder is still Admins only."
        : "Nobody is listed yet, so this folder is still open to everyone, by role."}
    </p>
  )
}

function AccessCard({
  folderId,
  permissions,
  readOnly,
}: {
  folderId: string
  permissions: FolderPermissions
  readOnly: boolean
}) {
  const save = useSetFolderPermissions(folderId)
  const { principal } = useRouteContext({ from: "/_authed" })
  const addInput = useRef<HTMLInputElement>(null)
  const [revealed, setRevealed] = useState(false)
  const [confirming, setConfirming] = useState<Confirming | null>(null)
  const [problem, setProblem] = useState<string | null>(null)
  const entries = permissions.entries
  const adminsOnly = permissions.admins_only && !revealed
  const listed = !adminsOnly && (entries.length > 0 || revealed)
  const access: Access = adminsOnly ? "admins" : listed ? "listed" : "everyone"
  const pending = save.isPending
  const listedEmails = new Set(
    entries.flatMap((entry) =>
      entry.user === undefined ? [] : [entry.user.email.toLowerCase()]
    )
  )

  function apply(change: GrantChange, onDone?: () => void) {
    setProblem(null)
    save.mutate(
      { entries: entriesForPut(entries, change) },
      {
        onSuccess: () => {
          toast.success("Access updated")
          onDone?.()
        },
        onError: (error) => setProblem(problemText(error, change)),
      }
    )
  }

  function remove(entry: Entry) {
    if (entries.length === 1) setConfirming("clear")
    else apply({ kind: "remove", entry }, () => addInput.current?.focus())
  }

  function chooseAccess(next: Access) {
    if (next === "listed") {
      setRevealed(true)
      return
    }
    if (next === "admins") setConfirming("admins")
    else if (entries.length > 0) setConfirming("clear")
    else if (permissions.admins_only) setConfirming("open")
    else setRevealed(false)
  }

  function confirm(target: Confirming) {
    setProblem(null)
    save.mutate(
      { entries: [], admins_only: target === "admins" },
      {
        onSuccess: () => {
          toast.success("Access updated")
          setRevealed(false)
          setConfirming(null)
        },
        onError: (error) => setProblem(problemText(error, null)),
      }
    )
  }

  function changeConfirmOpen(open: boolean) {
    if (open || pending) return
    setConfirming(null)
    setProblem(null)
    save.reset()
  }

  return (
    <SettingsCard title={title}>
      {readOnly ? (
        <p className="border-b px-4 py-3 text-13">{accessLabels[access]}</p>
      ) : (
        <AccessChoice
          access={access}
          mayChooseAdminsOnly={roleAtLeast(principal.role, "admin")}
          disabled={pending}
          onChoose={chooseAccess}
        />
      )}
      {listed ? (
        <GrantTable
          entries={entries}
          readOnly={readOnly}
          pending={pending}
          onSetLevel={(entry, level) =>
            apply({ kind: "setLevel", entry, level })
          }
          onRemove={remove}
        />
      ) : null}
      {listed && entries.length === 0 ? (
        <NobodyListed adminsOnly={permissions.admins_only} />
      ) : null}
      {listed && !readOnly ? (
        <AddGrantForm
          inputRef={addInput}
          listedEmails={listedEmails}
          pending={pending}
          onAdd={apply}
        />
      ) : null}
      {problem !== null && confirming === null ? (
        <div className="px-4 pb-3">
          <Alert variant="destructive">
            <AlertDescription>{problem}</AlertDescription>
          </Alert>
        </div>
      ) : null}
      <ConfirmAccessDialog
        confirming={confirming}
        count={entries.length}
        problem={problem}
        pending={pending}
        onOpenChange={changeConfirmOpen}
        onConfirm={confirm}
      />
    </SettingsCard>
  )
}

function GrantTable({
  entries,
  readOnly,
  pending,
  onSetLevel,
  onRemove,
}: {
  entries: Entry[]
  readOnly: boolean
  pending: boolean
  onSetLevel: (entry: Entry, level: Level) => void
  onRemove: (entry: Entry) => void
}) {
  return (
    <ul aria-label="Users and groups with access" className="border-b">
      {entries.map((entry) => {
        const name = entryName(entry)
        return (
          <li
            key={entryKey(entry)}
            className="flex flex-wrap items-center gap-x-3 gap-y-2 border-b px-4 py-3"
          >
            <div className="min-w-0 flex-1 basis-48">
              <GranteeLabel entry={entry} />
            </div>
            <div className="flex items-center gap-2">
              {readOnly ? (
                <span className="text-13">{levelLabels[entry.level]}</span>
              ) : (
                <>
                  <LevelSelect
                    label={`Access for ${name}`}
                    value={entry.level}
                    options={levelOptions(entry)}
                    disabled={pending}
                    onChange={(level) => onSetLevel(entry, level)}
                  />
                  <Button
                    variant="outline"
                    size="sm"
                    className="font-normal"
                    aria-label={`Remove ${name}`}
                    disabled={pending}
                    focusableWhenDisabled
                    onClick={() => onRemove(entry)}
                  >
                    Remove
                  </Button>
                </>
              )}
            </div>
          </li>
        )
      })}
      <li className="flex flex-wrap items-center gap-x-3 gap-y-1 px-4 py-3 text-13 text-muted-foreground">
        <span className="flex min-w-0 flex-1 basis-48 items-center gap-2.5">
          <Mark text="A" round={false} />
          Instance admins
        </span>
        <span>Admin, always</span>
      </li>
    </ul>
  )
}

function entryName(entry: Entry): string {
  return entry.kind === "user" ? (entry.user?.name ?? "") : (entry.group ?? "")
}

function Mark({ text, round }: { text: string; round: boolean }) {
  return (
    <span
      aria-hidden="true"
      className={cn(
        "grid size-[26px] flex-none place-items-center border text-11 font-semibold",
        round ? "rounded-full" : "rounded-control"
      )}
    >
      {text.slice(0, 1).toUpperCase()}
    </span>
  )
}

function GranteeLabel({ entry }: { entry: Entry }) {
  const name = entryName(entry)
  const detail =
    entry.kind === "user"
      ? entry.user === undefined
        ? ""
        : `${entry.user.email}, ${roleLabels[entry.user.role]} on this server`
      : `${entry.team_id === undefined ? "Group" : "User group"}, ${usersText(entry.member_count ?? 0)}`
  return (
    <span className="flex items-center gap-2.5">
      <Mark text={name} round={entry.kind === "user"} />
      <span className="flex min-w-0 flex-col">
        <span className="font-medium wrap-anywhere">{name}</span>
        <span className="text-xs wrap-anywhere text-muted-foreground">
          {detail}
        </span>
      </span>
    </span>
  )
}

function LevelSelect({
  label,
  value,
  options,
  disabled,
  size = "sm",
  onChange,
}: {
  label: string
  size?: "sm" | "default"
  value: Level
  options: ReturnType<typeof levelOptions>
  disabled: boolean
  onChange: (level: Level) => void
}) {
  return (
    <Select
      items={options.map(({ level }) => ({
        value: level,
        label: levelLabels[level],
      }))}
      value={value}
      disabled={disabled}
      onValueChange={(next) => {
        if (next !== null && next !== value) onChange(next)
      }}
    >
      <SelectTrigger size={size} className="w-28" aria-label={label}>
        <SelectValue />
      </SelectTrigger>
      <SelectContent
        alignItemWithTrigger={false}
        align="start"
        className="w-64 max-w-[calc(100vw-2rem)]"
      >
        {options.map(({ level, disabledReason }) => (
          <SelectItem
            key={level}
            value={level}
            disabled={disabledReason !== null}
          >
            <span className="flex flex-col py-0.5">
              <span>{levelLabels[level]}</span>
              {disabledReason === null ? null : (
                <span className="text-xs whitespace-normal text-muted-foreground">
                  {disabledReason}
                </span>
              )}
            </span>
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}

function AddGrantForm({
  inputRef,
  listedEmails,
  pending,
  onAdd,
}: {
  inputRef: Ref<HTMLInputElement>
  listedEmails: ReadonlySet<string>
  pending: boolean
  onAdd: (change: GrantChange, onDone: () => void) => void
}) {
  const instance = useQuery(instanceQuery())
  const { principal } = useRouteContext({ from: "/_authed" })
  const mayListUsers = roleAtLeast(principal.role, "admin")
  const users = useQuery({ ...usersQuery(), enabled: mayListUsers })
  const suggestions = mayListUsers
    ? (users.data ?? [])
        .map((user) => user.email)
        .filter((email) => !listedEmails.has(email.toLowerCase()))
    : null
  const [draft, setDraft] = useState("")
  const [level, setLevel] = useState<Level>("view")
  const [draftError, setDraftError] = useState<string | null>(null)
  const errorId = useId()
  const provider = instance.data?.oidc_provider_name || "your identity provider"
  const parsed = parseGrantee(draft)
  const options = levelOptions("error" in parsed ? { group: draft } : parsed)

  function submit(event: SubmitEvent) {
    event.preventDefault()
    if (pending) return
    const grantee = parseGrantee(draft)
    if ("error" in grantee) {
      setDraftError(grantee.error)
      return
    }
    setDraftError(null)
    onAdd({ kind: "add", grantee, level }, () => {
      setDraft("")
      setLevel("view")
    })
  }

  return (
    <form
      onSubmit={submit}
      className="flex flex-wrap items-start gap-2 border-b px-4 py-3"
    >
      <div className="min-w-[240px] flex-1">
        <GranteeInput
          value={draft}
          onChange={(next) => {
            setDraft(next)
            setDraftError(null)
          }}
          suggestions={suggestions}
          inputRef={inputRef}
          placeholder={`Email or group name from ${provider}`}
          invalid={draftError !== null}
          describedBy={draftError === null ? undefined : errorId}
        />
        {draftError === null ? null : (
          <p id={errorId} className="mt-1 text-xs text-destructive">
            {draftError}
          </p>
        )}
      </div>
      <LevelSelect
        label="Access for the new user or group"
        value={level}
        options={options}
        disabled={pending}
        size="default"
        onChange={setLevel}
      />
      <Button
        type="submit"
        disabled={draft.trim() === "" || pending}
        aria-busy={pending}
      >
        {pending ? (
          <LoaderCircleIcon
            aria-hidden="true"
            className="motion-safe:animate-spin"
          />
        ) : (
          <PlusIcon aria-hidden="true" />
        )}
        Add
      </Button>
    </form>
  )
}
