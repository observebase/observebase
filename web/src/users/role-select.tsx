import { useRef, useState } from "react"
import { useQuery } from "@tanstack/react-query"
import { useNavigate, useRouteContext } from "@tanstack/react-router"
import { LoaderCircleIcon, LockIcon } from "lucide-react"
import { toast } from "sonner"

import { problemText } from "@/api/errors"
import { meQuery } from "@/api/me"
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
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"
import { refreshSession } from "@/lib/auth"
import {
  heldRoles,
  memberRoles,
  roleLabels,
  roles,
  type HeldRole,
  type MemberRole,
  type PrincipalRole,
  type Role,
} from "@/lib/roles"

import { setRoleProblems, useSetRole, type User } from "./queries"
import { RoleSourceLine } from "./role-source-line"

type PickerProps<R extends PrincipalRole> = {
  value: R
  onValueChange: (role: R) => void
  disabled?: boolean
  id?: string
  size?: "sm" | "default"
  className?: string
  "aria-label"?: string
  triggerRef?: React.Ref<HTMLButtonElement>
}

export function RoleSelect(props: PickerProps<Role>) {
  return <RolePicker choices={roles} {...props} />
}

export function AccountRoleSelect({
  viewerRole,
  ...props
}: PickerProps<HeldRole> & { viewerRole: PrincipalRole }) {
  const offersSuperuser =
    viewerRole === "superuser" || props.value === "superuser"
  return <RolePicker choices={offersSuperuser ? heldRoles : roles} {...props} />
}

function RolePicker<R extends PrincipalRole>({
  choices,
  value,
  onValueChange,
  disabled,
  id,
  size,
  className,
  "aria-label": ariaLabel,
  triggerRef,
}: PickerProps<R> & { choices: readonly R[] }) {
  return (
    <Select
      items={choices.map((role) => ({ value: role, label: roleLabels[role] }))}
      value={value}
      disabled={disabled}
      onValueChange={(next) => {
        if (next !== null) onValueChange(next)
      }}
    >
      <SelectTrigger
        ref={triggerRef}
        id={id}
        size={size}
        aria-label={ariaLabel}
        className={className}
      >
        <SelectValue />
      </SelectTrigger>
      <SelectContent alignItemWithTrigger={false} align="start">
        {choices.map((role) => (
          <SelectItem key={role} value={role}>
            {roleLabels[role]}
          </SelectItem>
        ))}
      </SelectContent>
    </Select>
  )
}

export function UserRole({ user }: { user: User }) {
  const { principal } = useRouteContext({ from: "/_authed" })
  const navigate = useNavigate()
  const setRole = useSetRole()
  const trigger = useRef<HTMLButtonElement>(null)
  const [confirming, setConfirming] = useState<MemberRole | null>(null)
  const [problem, setProblem] = useState<string | null>(null)
  const isMe = principal.id === user.id
  const grantsAuditor = useQuery(meQuery()).data?.grants_auditor === true
  const isAuditor = user.role === "auditor"
  const locked =
    user.role_locked || (isAuditor && principal.install_superuser !== true)
  const shown = setRole.isPending ? setRole.variables.role : user.role

  function apply(role: MemberRole) {
    setProblem(null)
    setRole.mutate(
      { id: user.id, role },
      {
        onSuccess: () => {
          setConfirming(null)
          if (isMe) {
            void refreshSession()
              .catch(() => undefined)
              .then(() => navigate({ to: "/" }))
            return
          }
          toast.success(
            `Changed the role of ${user.name} to ${roleLabels[role]}`
          )
        },
        onError: (error) => {
          const text = problemText(error, setRoleProblems)
          if (isMe) setProblem(text)
          else toast.error(text)
        },
      }
    )
  }

  function choose(role: MemberRole) {
    if (role === user.role) return
    if (isMe) {
      setConfirming(role)
      return
    }
    apply(role)
  }

  function changeOpen(open: boolean) {
    if (open || setRole.isPending) return
    setConfirming(null)
    setProblem(null)
    setRole.reset()
  }

  return (
    <span className="flex min-w-0 flex-col items-start gap-0.5">
      {locked ? (
        <span className="inline-flex min-h-7 items-center gap-1.5">
          <LockIcon aria-hidden="true" className="size-3 flex-none" />
          {roleLabels[user.role]}
        </span>
      ) : (
        <RolePicker
          choices={grantsAuditor || isAuditor ? memberRoles : roles}
          triggerRef={trigger}
          size="sm"
          className="w-32"
          aria-label={`Role for ${user.name}`}
          value={shown}
          disabled={setRole.isPending}
          onValueChange={choose}
        />
      )}
      <RoleSourceLine user={user} />
      {user.superuser ? (
        <span
          className="block max-w-full truncate text-xs text-muted-foreground"
          title="Reaches everything on this server, whatever the role here"
        >
          Superuser
        </span>
      ) : null}
      <AlertDialog open={confirming !== null} onOpenChange={changeOpen}>
        <AlertDialogContent finalFocus={trigger}>
          <AlertDialogHeader>
            <AlertDialogTitle>
              Change your own role to {confirming && roleLabels[confirming]}?
            </AlertDialogTitle>
          </AlertDialogHeader>
          {problem !== null ? (
            <Alert variant="destructive">
              <AlertDescription>{problem}</AlertDescription>
            </Alert>
          ) : null}
          <AlertDialogFooter>
            <AlertDialogCancel aria-disabled={setRole.isPending}>
              Cancel
            </AlertDialogCancel>
            <AlertDialogAction
              disabled={setRole.isPending}
              focusableWhenDisabled
              aria-busy={setRole.isPending}
              onClick={() => confirming !== null && apply(confirming)}
            >
              {setRole.isPending ? (
                <LoaderCircleIcon
                  aria-hidden="true"
                  className="motion-safe:animate-spin"
                />
              ) : null}
              Change role
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </span>
  )
}
