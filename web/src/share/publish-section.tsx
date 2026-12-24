import { useState } from "react"
import { useQuery } from "@tanstack/react-query"
import { toast } from "sonner"

import { loadProblemText } from "@/api/errors"
import { LoadProblem } from "@/components/load-problem"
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
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select"
import { Skeleton } from "@/components/ui/skeleton"
import { useMoveDashboard } from "@/dashboards/queries"
import { foldersQuery } from "@/folders/queries"
import { couldNotLoad } from "@/lib/copy"

import { publishAudience, publishTargets } from "./publish"

export function PublishSection({
  dashboardId,
  title,
  headingId,
}: {
  dashboardId: string
  title: string
  headingId: string
}) {
  const folders = useQuery(foldersQuery())
  const move = useMoveDashboard(dashboardId)
  const [chosen, setChosen] = useState<string>()
  const [confirming, setConfirming] = useState(false)

  const targets = folders.data === undefined ? [] : publishTargets(folders.data)
  const target = targets.find((folder) => folder.id === chosen) ?? targets.at(0)
  const folderItems = targets.map((folder) => ({
    value: folder.id,
    label: folder.title,
  }))

  function publish() {
    if (target === undefined) return
    setConfirming(false)
    move.mutateAsync({ id: dashboardId, folderId: target.id }).then(
      () => toast.success(`Published to ${target.title}`),
      (error: unknown) =>
        toast.error(
          `Could not publish to ${target.title}. ${loadProblemText(error)}`
        )
    )
  }

  return (
    <section
      aria-labelledby={headingId}
      className="flex flex-col gap-2"
      aria-busy={folders.isPending}
    >
      <h3 id={headingId} className="text-13 font-semibold">
        Only you can see this dashboard
      </h3>
      {folders.isError ? (
        <LoadProblem
          title={couldNotLoad("your folders")}
          detail={loadProblemText(folders.error)}
          retrying={folders.isFetching}
          onRetry={() => void folders.refetch()}
        />
      ) : folders.isPending ? (
        <Skeleton className="h-16 w-full animate-none motion-safe:animate-pulse" />
      ) : target === undefined ? (
        <p className="text-xs text-muted-foreground">
          You cannot edit any shared folder yet.
        </p>
      ) : (
        <>
          <div className="flex gap-1.5">
            <Select
              items={folderItems}
              value={target.id}
              onValueChange={(next) => {
                if (next !== null) setChosen(next)
              }}
            >
              <SelectTrigger
                aria-label="Folder to publish to"
                className="min-w-0 flex-1"
              >
                <SelectValue />
              </SelectTrigger>
              <SelectContent alignItemWithTrigger={false} align="start">
                {folderItems.map((item) => (
                  <SelectItem key={item.value} value={item.value}>
                    {item.label}
                  </SelectItem>
                ))}
              </SelectContent>
            </Select>
            <Button onClick={() => setConfirming(true)}>Publish</Button>
          </div>
          <p className="text-xs text-muted-foreground">
            {publishAudience(target)}
          </p>
          <AlertDialog open={confirming} onOpenChange={setConfirming}>
            <AlertDialogContent>
              <AlertDialogHeader>
                <AlertDialogTitle>Publish to {target.title}?</AlertDialogTitle>
                <AlertDialogDescription>
                  {title} leaves My Dashboards and moves into {target.title}.{" "}
                  {publishAudience(target)} To have a private copy again,
                  duplicate it into My Dashboards.
                </AlertDialogDescription>
              </AlertDialogHeader>
              <AlertDialogFooter>
                <AlertDialogCancel>Cancel</AlertDialogCancel>
                <AlertDialogAction onClick={publish}>
                  Publish to {target.title}
                </AlertDialogAction>
              </AlertDialogFooter>
            </AlertDialogContent>
          </AlertDialog>
        </>
      )}
    </section>
  )
}
