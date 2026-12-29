import { useState, type RefObject } from "react"
import { useNavigate } from "@tanstack/react-router"
import { LinkIcon, MoreHorizontalIcon, Trash2Icon } from "lucide-react"
import { toast } from "sonner"

import { problemText } from "@/api/errors"
import { Button } from "@/components/ui/button"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { dashboardLink, observationPath } from "@/lib/links"
import { useNarrow } from "@/lib/use-narrow"
import { appUrl } from "@/lib/workspace-base"

import { DeleteObservationsDialog } from "./delete-dialog"
import { makeDashboardProblem } from "./make-dashboard-problem"
import {
  useDraftPostmortem,
  useMakeDashboard,
  usePinObservation,
  type Observation,
} from "./queries"

export type RcaAction = { label: string; onSelect: () => void }

async function copyLink(id: string) {
  try {
    await navigator.clipboard.writeText(appUrl(observationPath(id)))
    toast.success("Link copied")
  } catch {
    toast.error("Could not copy the link")
  }
}

export function ShareButton({ observationId }: { observationId: string }) {
  if (useNarrow()) return null
  return (
    <Button
      size="icon-sm"
      aria-label="Share"
      title="Share"
      onClick={() => void copyLink(observationId)}
    >
      <LinkIcon aria-hidden="true" />
    </Button>
  )
}

export function ObservationMenu({
  observation,
  onMove,
  moreButtonRef,
  rca,
}: {
  observation: Observation
  onMove: () => void
  moreButtonRef: RefObject<HTMLButtonElement | null>
  rca: RcaAction | null
}) {
  const canMove = observation.allowed_actions.includes("move")
  const canDelete = observation.allowed_actions.includes("delete")
  const canDraft = observation.allowed_actions.includes("update")
  const canPin = observation.can_pin
  const canMake = (observation.blocks ?? []).some(
    (block) => block.kind === "panel" && block.state === "live"
  )
  const narrow = useNarrow()
  const [deleting, setDeleting] = useState(false)
  const navigate = useNavigate()
  const pin = usePinObservation(observation.id)
  const make = useMakeDashboard({ observationId: observation.id })
  const draft = useDraftPostmortem(observation.id)
  const pinned = observation.pinned || pin.isSuccess

  return (
    <>
      {narrow ||
      canDraft ||
      canMove ||
      canDelete ||
      canPin ||
      canMake ||
      rca !== null ? (
        <DropdownMenu>
          <DropdownMenuTrigger
            render={
              <Button
                ref={moreButtonRef}
                size="icon-sm"
                className="narrow:size-11"
                aria-label="More actions"
                title="More"
              />
            }
          >
            <MoreHorizontalIcon aria-hidden="true" />
          </DropdownMenuTrigger>
          <DropdownMenuContent align="end" className="min-w-max">
            {narrow ? (
              <DropdownMenuItem onClick={() => void copyLink(observation.id)}>
                Copy link
              </DropdownMenuItem>
            ) : null}
            {rca === null ? null : (
              <DropdownMenuItem onClick={rca.onSelect}>
                {rca.label}
              </DropdownMenuItem>
            )}
            {canDraft ? (
              <DropdownMenuItem
                disabled={draft.isPending}
                onClick={() =>
                  draft.mutate(undefined, {
                    onSuccess: () =>
                      toast.success("Added a postmortem draft to the page"),
                    onError: (error) => toast.error(problemText(error)),
                  })
                }
              >
                Draft a postmortem
              </DropdownMenuItem>
            ) : null}
            {canPin ? (
              <DropdownMenuItem
                disabled={pinned || pin.isPending}
                onClick={() =>
                  pin.mutate(undefined, {
                    onSuccess: () => toast.success("Pinned to the dashboard"),
                    onError: (error) => toast.error(problemText(error)),
                  })
                }
              >
                {pinned ? "Pinned to dashboard" : "Pin to dashboard"}
              </DropdownMenuItem>
            ) : null}
            {canMake ? (
              <DropdownMenuItem
                disabled={make.isPending}
                onClick={() =>
                  make.mutate(undefined, {
                    onSuccess: (saved) =>
                      void navigate(
                        dashboardLink(saved.dashboard.id, saved.dashboard.title)
                      ),
                    onError: (error) =>
                      toast.error(
                        makeDashboardProblem(error, observation.blocks ?? [])
                      ),
                  })
                }
              >
                Make a dashboard
              </DropdownMenuItem>
            ) : null}
            {canMove ? (
              <DropdownMenuItem onClick={onMove}>
                Move to folder
              </DropdownMenuItem>
            ) : null}
            {canDelete ? (
              <DropdownMenuItem
                variant="destructive"
                onClick={() => setDeleting(true)}
              >
                <Trash2Icon aria-hidden="true" />
                Delete observation
              </DropdownMenuItem>
            ) : null}
          </DropdownMenuContent>
        </DropdownMenu>
      ) : null}
      <DeleteObservationsDialog
        targets={[{ id: observation.id, title: observation.title }]}
        open={deleting}
        onOpenChange={setDeleting}
        onDeleted={() => void navigate({ to: "/observations" })}
      />
    </>
  )
}
