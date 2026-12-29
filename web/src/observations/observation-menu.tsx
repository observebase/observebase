import { useState, type RefObject } from "react"
import { useNavigate } from "@tanstack/react-router"
import { Trash2Icon } from "lucide-react"
import { toast } from "sonner"

import { problemText } from "@/api/errors"
import { MoreActions } from "@/components/more-actions"
import { DropdownMenuItem } from "@/components/ui/dropdown-menu"
import { copyLink } from "@/lib/copy-link"
import { dashboardLink, observationPath } from "@/lib/links"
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

export function ObservationMenu({
  observation,
  onOpenHistory,
  onMove,
  moreButtonRef,
  rca,
}: {
  observation: Observation
  onOpenHistory: () => void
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
  const [deleting, setDeleting] = useState(false)
  const navigate = useNavigate()
  const pin = usePinObservation(observation.id)
  const make = useMakeDashboard({ observationId: observation.id })
  const draft = useDraftPostmortem(observation.id)
  const pinned = observation.pinned || pin.isSuccess

  return (
    <>
      <MoreActions ref={moreButtonRef}>
        <DropdownMenuItem onClick={onOpenHistory}>
          Version history
        </DropdownMenuItem>
        <DropdownMenuItem
          onClick={() => void copyLink(appUrl(observationPath(observation.id)))}
        >
          Copy link
        </DropdownMenuItem>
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
          <DropdownMenuItem onClick={onMove}>Move to folder</DropdownMenuItem>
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
      </MoreActions>
      <DeleteObservationsDialog
        targets={[{ id: observation.id, title: observation.title }]}
        open={deleting}
        onOpenChange={setDeleting}
        onDeleted={() => void navigate({ to: "/observations" })}
      />
    </>
  )
}
