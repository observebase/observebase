import { useMemo, type Ref } from "react"

import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert"
import { Button } from "@/components/ui/button"
import { MergeConflicts } from "@/dashboards/edit/merge-conflicts"
import { panelTitles } from "@/history/diff-groups"
import { type Dashboard } from "@/spec"

import { NewerVersionNotice } from "./newer-version-notice"
import { SaveProblem, showsProblem, type Problem } from "./save-problem"

import type { useNewerVersion } from "./use-newer-version"

export function KeptChanges({
  onRestore,
  onDrop,
}: {
  onRestore: () => void
  onDrop: () => void
}) {
  return (
    <Alert>
      <AlertTitle>Your unsaved changes were kept.</AlertTitle>
      <AlertDescription>
        <p>They were still open when your session ended.</p>
        <div className="mt-2 flex gap-2">
          <Button size="xs" onClick={onRestore}>
            Restore my changes
          </Button>
          <Button size="xs" variant="outline" onClick={onDrop}>
            Discard them
          </Button>
        </div>
      </AlertDescription>
    </Alert>
  )
}

export function SaveNotices({
  problem,
  newest,
  noticeRef,
  spec,
  panelId,
  onReload,
  onRetry,
  onSaveAnyway,
}: {
  problem: Problem | null
  newest: ReturnType<typeof useNewerVersion>
  noticeRef: Ref<HTMLDivElement>
  spec: Dashboard
  panelId: string
  onReload: () => void
  onRetry: () => void
  onSaveAnyway: () => void
}) {
  const titles = useMemo(() => panelTitles(spec), [spec])
  if (newest.newer === 0 && !showsProblem(problem)) return null
  return (
    <div className="flex max-h-[40%] flex-col gap-2 overflow-auto px-4 pb-3">
      {newest.newer > 0 ? (
        <Alert
          ref={noticeRef}
          tabIndex={-1}
          className="outline-none focus-visible:border-ring focus-visible:ring-2 focus-visible:ring-ring"
        >
          {problem?.kind === "conflict" ? (
            <MergeConflicts
              conflicts={problem.conflicts}
              titles={titles}
              latest={problem.latest}
              onReload={onReload}
            />
          ) : (
            <NewerVersionNotice
              version={newest.shownVersion}
              author={newest.author}
              overlaps={newest.overlaps}
            />
          )}
        </Alert>
      ) : null}
      {problem ? (
        <SaveProblem
          problem={problem}
          panelId={panelId}
          onRetry={onRetry}
          onSaveAnyway={onSaveAnyway}
        />
      ) : null}
    </div>
  )
}
