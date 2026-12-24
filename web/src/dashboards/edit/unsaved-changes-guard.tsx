import { useBlocker } from "@tanstack/react-router"

import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog"

import { isDirtyNow, useLayoutStore } from "./layout-store"

type DiscardDialogProps = {
  open: boolean
  finalFocus?: () => HTMLElement | boolean | null
  onKeep: () => void
  onDiscard: () => void
}

export function DiscardLayoutDialog({
  open,
  finalFocus,
  onKeep,
  onDiscard,
}: DiscardDialogProps) {
  return (
    <AlertDialog
      open={open}
      onOpenChange={(next) => {
        if (!next) onKeep()
      }}
    >
      <AlertDialogContent finalFocus={finalFocus}>
        <AlertDialogHeader>
          <AlertDialogTitle>Discard unsaved layout changes?</AlertDialogTitle>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel>Keep editing</AlertDialogCancel>
          <AlertDialogAction variant="destructive" onClick={onDiscard}>
            Discard
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}

type GuardedLocation = {
  routeId: string
  params: Record<string, string | undefined>
  search: unknown
}

function pinnedVersion(location: GuardedLocation): string | undefined {
  const search = location.search
  if (typeof search !== "object" || search === null || !("version" in search)) {
    return undefined
  }
  const version = search.version
  if (version === undefined) return undefined
  if (typeof version === "string") return version
  if (typeof version === "number" || typeof version === "boolean") {
    return String(version)
  }
  return JSON.stringify(version)
}

function shouldBlockNavigation({
  current,
  next,
}: {
  current: GuardedLocation
  next: GuardedLocation
}) {
  return (
    isDirtyNow() &&
    (current.routeId !== next.routeId ||
      current.params.dashboardId !== next.params.dashboardId ||
      pinnedVersion(current) !== pinnedVersion(next))
  )
}

function beforeUnload() {
  return isDirtyNow()
}

export function UnsavedChangesGuard() {
  const end = useLayoutStore((state) => state.end)
  const blocker = useBlocker({
    shouldBlockFn: shouldBlockNavigation,
    enableBeforeUnload: beforeUnload,
    withResolver: true,
  })
  return (
    <DiscardLayoutDialog
      open={blocker.status === "blocked"}
      onKeep={() => blocker.reset?.()}
      onDiscard={() => {
        end()
        blocker.proceed?.()
      }}
    />
  )
}
