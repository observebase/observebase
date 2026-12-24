import { useState } from "react"
import { useQueryClient } from "@tanstack/react-query"
import { LoaderCircleIcon } from "lucide-react"
import { toast } from "sonner"

import {
  ApiError,
  NetworkError,
  unreachableText,
  type ApiIssue,
} from "@/api/errors"
import { isTransient, issueLines } from "@/api/issues"
import { dashboardKeys } from "@/api/keys"
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog"
import { Alert, AlertDescription } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { useLatestPermissions } from "@/dashboards/permissions"
import { latestDashboardQuery, useRestoreVersion } from "@/dashboards/queries"
import { withWarning } from "@/dashboards/save-outcome"

type Props = {
  dashboardId: string
  version: number
  latestVersion: number
  onRestored: () => void
}

type Problem =
  | { kind: "conflict"; latest: number }
  | { kind: "invalid"; issues: ApiIssue[] }
  | { kind: "failed"; message: string }

function problemFrom(error: unknown): Problem {
  if (error instanceof ApiError) {
    if (error.status === 409 && error.latestVersion !== undefined) {
      return { kind: "conflict", latest: error.latestVersion }
    }
    if (error.status === 422) return { kind: "invalid", issues: error.issues }
    return { kind: "failed", message: error.message }
  }
  if (error instanceof NetworkError) {
    return { kind: "failed", message: unreachableText }
  }
  return {
    kind: "failed",
    message: error instanceof Error ? error.message : "The restore failed.",
  }
}

export function RestoreVersionButton({
  dashboardId,
  version,
  latestVersion,
  onRestored,
}: Props) {
  const [open, setOpen] = useState(false)
  const [problem, setProblem] = useState<Problem | null>(null)
  const [openedAt, setOpenedAt] = useState(latestVersion)
  const [knownLatest, setKnownLatest] = useState(0)
  const queryClient = useQueryClient()
  const restore = useRestoreVersion(dashboardId)
  const canEdit = useLatestPermissions(dashboardId).edit
  const parent = Math.max(openedAt, knownLatest)
  const conflicted = knownLatest > 0

  function openDialog() {
    setOpenedAt(latestVersion)
    setOpen(true)
  }

  function changeOpen(next: boolean) {
    if (!next && restore.isPending) return
    setOpen(next)
    if (!next) {
      setProblem(null)
      setKnownLatest(0)
      restore.reset()
    }
  }

  function confirm() {
    setProblem(null)
    restore.mutate(
      { version, parent_version: parent },
      {
        onSuccess: (saved) => {
          toast.success(
            withWarning(
              `Restored version ${version} as version ${saved.version.version}`,
              saved.warning
            )
          )
          setOpen(false)
          onRestored()
        },
        onError: (error) => {
          const next = problemFrom(error)
          setProblem(next)
          if (next.kind !== "conflict") return
          setKnownLatest(next.latest)
          void queryClient
            .query({
              ...latestDashboardQuery(queryClient, dashboardId),
              staleTime: 0,
            })
            .catch(() => undefined)
          void queryClient.invalidateQueries({
            queryKey: dashboardKeys.history(dashboardId),
          })
        },
      }
    )
  }

  if (!canEdit) return null

  return (
    <>
      <Button
        variant="outline"
        size="sm"
        aria-label={`Restore version ${version}`}
        onClick={openDialog}
      >
        Restore
      </Button>
      <AlertDialog open={open} onOpenChange={changeOpen}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>Restore version {version}?</AlertDialogTitle>
          </AlertDialogHeader>
          {problem?.kind === "conflict" ? (
            <Alert>
              <AlertDescription className="text-foreground">
                Version {problem.latest} was saved meanwhile.
              </AlertDescription>
            </Alert>
          ) : null}
          {problem?.kind === "invalid" ? (
            <Alert variant="destructive">
              <AlertDescription>
                <p>
                  {problem.issues.length > 0 &&
                  problem.issues.every(isTransient)
                    ? "This version could not be restored right now."
                    : "This version cannot be restored."}
                </p>
                <ul className="list-disc pl-4">
                  {issueLines(problem.issues).map((line) => (
                    <li key={line}>{line}</li>
                  ))}
                </ul>
              </AlertDescription>
            </Alert>
          ) : null}
          {problem?.kind === "failed" ? (
            <Alert variant="destructive">
              <AlertDescription>{problem.message}</AlertDescription>
            </Alert>
          ) : null}
          <AlertDialogFooter>
            <AlertDialogCancel aria-disabled={restore.isPending}>
              Cancel
            </AlertDialogCancel>
            <AlertDialogAction
              disabled={restore.isPending}
              focusableWhenDisabled
              aria-busy={restore.isPending}
              onClick={confirm}
            >
              {restore.isPending ? (
                <LoaderCircleIcon
                  aria-hidden="true"
                  className="motion-safe:animate-spin"
                />
              ) : null}
              {conflicted ? `Restore on top of version ${parent}` : "Restore"}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  )
}
