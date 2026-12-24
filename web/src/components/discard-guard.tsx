import { useCallback, useEffect, useRef, useState, type ReactNode } from "react"
import { deepEqual, useBlocker } from "@tanstack/react-router"

import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog"

type Place = { pathname: string; search: unknown }

export function leavesPage(current: Place, next: Place): boolean {
  return (
    current.pathname !== next.pathname || deepEqual(current.search, next.search)
  )
}

type Options = {
  unsaved: boolean
  title: string
  keep?: string
  discard?: string
}

export type DiscardGuard = {
  confirm: (action: () => void) => void
  leave: (action: () => void) => void
  dialog: ReactNode
}

export function useDiscardGuard({
  unsaved,
  title,
  keep = "Keep editing",
  discard = "Discard",
}: Options): DiscardGuard {
  const holds = useRef(unsaved)
  const left = useRef(false)
  const [asked, setAsked] = useState<{ action: () => void } | null>(null)

  useEffect(() => {
    holds.current = unsaved
  }, [unsaved])

  const holding = useCallback(() => holds.current && !left.current, [])
  const shouldBlockFn = useCallback(
    ({ current, next }: { current: Place; next: Place }) =>
      holding() && leavesPage(current, next),
    [holding]
  )
  const blocker = useBlocker({
    shouldBlockFn,
    enableBeforeUnload: holding,
    withResolver: true,
  })

  const leave = useCallback((action: () => void) => {
    left.current = true
    action()
  }, [])

  const confirm = useCallback(
    (action: () => void) => {
      if (!holding()) {
        action()
        return
      }
      window.setTimeout(() => setAsked({ action }), 0)
    },
    [holding]
  )

  function keepEditing() {
    setAsked(null)
    if (blocker.status === "blocked") blocker.reset()
  }

  function discardChanges() {
    if (blocker.status === "blocked") {
      leave(blocker.proceed)
      return
    }
    const action = asked?.action
    setAsked(null)
    if (action) leave(action)
  }

  const dialog = (
    <AlertDialog
      open={asked !== null || blocker.status === "blocked"}
      onOpenChange={(open) => {
        if (!open) keepEditing()
      }}
    >
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>{title}</AlertDialogTitle>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel>{keep}</AlertDialogCancel>
          <AlertDialogAction variant="destructive" onClick={discardChanges}>
            {discard}
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )

  return { confirm, leave, dialog }
}
