import { useState, type RefObject } from "react"
import { useNavigate, useRouteContext } from "@tanstack/react-router"
import { LoaderCircleIcon } from "lucide-react"
import { toast } from "sonner"

import { ApiError, problemText } from "@/api/errors"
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
import { leaveSession } from "@/lib/auth"

import { useSignOutEverywhere, type User } from "./queries"

export function SignOutEverywhereDialog({
  user,
  trigger,
  open,
  onOpenChange,
}: {
  user: User
  trigger: RefObject<HTMLButtonElement | null>
  open: boolean
  onOpenChange: (open: boolean) => void
}) {
  const { principal } = useRouteContext({ from: "/_authed" })
  const navigate = useNavigate()
  const [problem, setProblem] = useState<string | null>(null)
  const signOut = useSignOutEverywhere(principal.id)
  const isMe = principal.id === user.id

  function changeOpen(next: boolean) {
    if (!next && signOut.isPending) return
    onOpenChange(next)
    if (!next) {
      setProblem(null)
      signOut.reset()
    }
  }

  function leave() {
    leaveSession()
    void navigate({ to: "/login" })
  }

  function confirm() {
    setProblem(null)
    signOut.mutate(user.id, {
      onSuccess: () => {
        if (isMe) {
          leave()
          return
        }
        toast.success(`Signed out ${user.name} everywhere`)
        onOpenChange(false)
      },
      onError: (error) => {
        if (isMe && error instanceof ApiError && error.status === 401) {
          leave()
          return
        }
        setProblem(
          problemText(error, { notFound: "This user no longer exists." })
        )
      },
    })
  }

  return (
    <AlertDialog open={open} onOpenChange={changeOpen}>
      <AlertDialogContent finalFocus={trigger}>
        <AlertDialogHeader>
          <AlertDialogTitle className="wrap-anywhere">
            Sign out {user.name} everywhere?
          </AlertDialogTitle>
        </AlertDialogHeader>
        {problem !== null ? (
          <Alert variant="destructive">
            <AlertDescription>{problem}</AlertDescription>
          </Alert>
        ) : null}
        <AlertDialogFooter>
          <AlertDialogCancel aria-disabled={signOut.isPending}>
            Cancel
          </AlertDialogCancel>
          <AlertDialogAction
            variant="destructive"
            disabled={signOut.isPending}
            focusableWhenDisabled
            aria-busy={signOut.isPending}
            onClick={confirm}
          >
            {signOut.isPending ? (
              <LoaderCircleIcon
                aria-hidden="true"
                className="motion-safe:animate-spin"
              />
            ) : null}
            Sign out everywhere
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}
