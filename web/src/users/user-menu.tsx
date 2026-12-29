import { useRef, useState, type RefObject } from "react"
import { useRouteContext } from "@tanstack/react-router"
import { EllipsisIcon, LoaderCircleIcon } from "lucide-react"
import { toast } from "sonner"

import { problemText } from "@/api/errors"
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
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"

import { deletedWithUser } from "./personal-items"
import { SignOutEverywhereDialog } from "./sign-out-everywhere-dialog"
import {
  actionsFor,
  isDeactivated,
  lifecycleProblems,
  withinReach,
  useUsersScope,
  useUserAction,
  type UserAction,
} from "./user-lifecycle"
import type { User } from "./queries"

const labels: Record<UserAction, string> = {
  remove_from_workspace: "Remove from workspace",
  deactivate: "Deactivate",
  reactivate: "Reactivate",
  remove: "Remove",
  grant_superuser: "Make Superuser",
  revoke_superuser: "Remove Superuser",
}

const closesFolders = "A folder that listed only them becomes Admins only."

const consequences: Partial<Record<UserAction, string>> = {
  remove_from_workspace: closesFolders,
  grant_superuser:
    "A Superuser reaches everything on this server: every setting, and other people's private chats, runs and My Dashboards.",
  revoke_superuser:
    "They keep their own role and lose access to everything else.",
}

function title(action: UserAction, user: User, workspace: string | null) {
  switch (action) {
    case "remove_from_workspace":
      return `Remove ${user.name} from ${workspace ?? "this workspace"}?`
    case "grant_superuser":
      return `Make ${user.name} a Superuser?`
    case "revoke_superuser":
      return `Stop ${user.name} being a Superuser?`
    default:
      return `${labels[action]} ${user.name}?`
  }
}

function doneText(action: UserAction, user: User, workspace: string | null) {
  switch (action) {
    case "remove_from_workspace":
      return `Removed ${user.name} from ${workspace ?? "this workspace"}`
    case "deactivate":
      return `Deactivated ${user.name}`
    case "reactivate":
      return `Reactivated ${user.name}`
    case "remove":
      return `Removed ${user.name}`
    case "grant_superuser":
      return `${user.name} is a Superuser`
    case "revoke_superuser":
      return `${user.name} is no longer a Superuser`
  }
}

function destructive(action: UserAction): boolean {
  return action !== "reactivate" && action !== "grant_superuser"
}

function ConfirmUserAction({
  user,
  action,
  trigger,
  onClose,
}: {
  user: User
  action: UserAction | null
  trigger: RefObject<HTMLButtonElement | null>
  onClose: () => void
}) {
  const change = useUserAction()
  const scope = useUsersScope()

  function changeOpen(next: boolean) {
    if (!next && change.isPending) return
    if (!next) {
      onClose()
      change.reset()
    }
  }

  function confirm() {
    if (action === null) return
    change.mutateAsync({ id: user.id, action }).then(
      () => {
        toast.success(doneText(action, user, scope.workspace))
        onClose()
      },
      () => {}
    )
  }

  const consequence =
    action === "remove"
      ? [deletedWithUser(user.personal_items), closesFolders]
          .filter((part) => part !== null)
          .join(" ")
      : action === null
        ? null
        : (consequences[action] ?? null)

  return (
    <AlertDialog open={action !== null} onOpenChange={changeOpen}>
      <AlertDialogContent finalFocus={trigger}>
        {action !== null ? (
          <>
            <AlertDialogHeader>
              <AlertDialogTitle className="wrap-anywhere">
                {title(action, user, scope.workspace)}
              </AlertDialogTitle>
              {consequence !== null ? (
                <AlertDialogDescription>{consequence}</AlertDialogDescription>
              ) : null}
            </AlertDialogHeader>
            {change.isError ? (
              <Alert variant="destructive">
                <AlertDescription>
                  {problemText(change.error, lifecycleProblems)}
                </AlertDescription>
              </Alert>
            ) : null}
            <AlertDialogFooter>
              <AlertDialogCancel aria-disabled={change.isPending}>
                Cancel
              </AlertDialogCancel>
              <AlertDialogAction
                variant={destructive(action) ? "destructive" : "default"}
                disabled={change.isPending}
                focusableWhenDisabled
                aria-busy={change.isPending}
                onClick={confirm}
              >
                {change.isPending ? (
                  <LoaderCircleIcon
                    aria-hidden="true"
                    className="motion-safe:animate-spin"
                  />
                ) : null}
                {labels[action]}
              </AlertDialogAction>
            </AlertDialogFooter>
          </>
        ) : null}
      </AlertDialogContent>
    </AlertDialog>
  )
}

export function UserMenu({ user }: { user: User }) {
  const { principal } = useRouteContext({ from: "/_authed" })
  const trigger = useRef<HTMLButtonElement>(null)
  const [confirming, setConfirming] = useState<UserAction | null>(null)
  const [signingOut, setSigningOut] = useState(false)
  const scope = useUsersScope()
  const actions = actionsFor(user, principal.id, scope)

  const signsOut = withinReach(user, scope) && !isDeactivated(user)

  if (actions.length === 0 && !signsOut) return null

  return (
    <>
      <DropdownMenu>
        <DropdownMenuTrigger
          render={
            <Button
              ref={trigger}
              size="icon-sm"
              className="narrow:size-11"
              aria-label={`More for ${user.name}`}
            />
          }
        >
          <EllipsisIcon aria-hidden="true" />
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end">
          {signsOut ? (
            <DropdownMenuItem onClick={() => setSigningOut(true)}>
              Sign out everywhere
            </DropdownMenuItem>
          ) : null}
          {signsOut && actions.length > 0 ? <DropdownMenuSeparator /> : null}
          {actions.map((action) => (
            <DropdownMenuItem
              key={action}
              variant={destructive(action) ? "destructive" : "default"}
              onClick={() => setConfirming(action)}
            >
              {labels[action]}
            </DropdownMenuItem>
          ))}
        </DropdownMenuContent>
      </DropdownMenu>
      <SignOutEverywhereDialog
        user={user}
        trigger={trigger}
        open={signingOut}
        onOpenChange={setSigningOut}
      />
      <ConfirmUserAction
        user={user}
        action={confirming}
        trigger={trigger}
        onClose={() => setConfirming(null)}
      />
    </>
  )
}
