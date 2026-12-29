import { useState } from "react"
import { Link } from "@tanstack/react-router"
import { toast } from "sonner"

import { AuthorMark } from "@/components/author-mark"
import { BylineName } from "@/components/byline-name"
import { RelativeTime } from "@/components/relative-time"
import { StatusLabel } from "@/components/status-label"
import { Button } from "@/components/ui/button"
import { actingLine, markOf } from "@/lib/author"

import { blockWriteProblem } from "./errors"
import { PageRangeControl } from "./page-range-control"
import { ResolveDialog, stateActionId } from "./resolve-dialog"
import { useReopenObservation, type Observation } from "./queries"

function StateLabel({ observation }: { observation: Observation }) {
  return observation.state === "open" ? (
    <StatusLabel tone="ok">Open</StatusLabel>
  ) : (
    <StatusLabel tone="none">Resolved</StatusLabel>
  )
}

export function StateAction({ observation }: { observation: Observation }) {
  const [resolving, setResolving] = useState(false)
  const reopen = useReopenObservation(observation.id)
  const canResolve = observation.allowed_actions.includes("resolve")
  const canReopen = observation.allowed_actions.includes("reopen")

  function reopenIt() {
    if (reopen.isPending) return
    reopen.mutate(undefined, {
      onError: (error) => toast.error(blockWriteProblem(error).text),
    })
  }

  return (
    <>
      {canResolve ? (
        <Button
          id={stateActionId}
          variant="outline"
          size="sm"
          className="narrow:h-11"
          onClick={() => setResolving(true)}
        >
          Resolve
        </Button>
      ) : null}
      {canReopen ? (
        <Button
          id={stateActionId}
          variant="outline"
          size="sm"
          className="narrow:h-11"
          aria-disabled={reopen.isPending || undefined}
          aria-busy={reopen.isPending || undefined}
          onClick={reopenIt}
        >
          Reopen
        </Button>
      ) : null}
      <ResolveDialog
        observation={observation}
        open={resolving}
        onOpenChange={setResolving}
      />
    </>
  )
}

export function ObservationByline({
  observation,
  folder,
}: {
  observation: Observation
  folder: { id: string; title: string }
}) {
  return (
    <div className="flex flex-col gap-3">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1.5 text-13">
        <StateLabel observation={observation} />
        <AuthorMark mark={markOf(observation.created_by)} size={20} />
        <span className="text-muted-foreground">
          Started by{" "}
          <BylineName
            name={observation.created_by.label}
            acting={actingLine(observation.created_by)}
          />{" "}
          · <RelativeTime iso={observation.created_at} />
        </span>
        <span className="text-muted-foreground">
          In{" "}
          <Link
            to="/f/$folderId"
            params={{ folderId: folder.id }}
            className="rounded-control text-foreground underline-offset-2 outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring"
          >
            {folder.title}
          </Link>
        </span>
        <PageRangeControl observation={observation} />
      </div>
      {observation.state !== "open" && observation.summary !== null ? (
        <div className="flex flex-col gap-0.5">
          <p className="text-xs text-muted-foreground">Summary</p>
          <p className="text-sm">{observation.summary}</p>
        </div>
      ) : null}
    </div>
  )
}
