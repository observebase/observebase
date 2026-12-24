import { useMemo } from "react"
import { toast } from "sonner"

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
import { panelTitle, type LayoutPanel } from "@/spec"

import { withoutPanel, withResponsive } from "./panel-edits"
import { duplicatePanelPatch, removePanelPatch } from "./panel-layout-patch"
import {
  quickChangeProblem,
  useQuickChange,
  type QuickChange,
} from "./quick-change"
import { saveToast } from "./save-outcome"

export type PanelLayoutActions = {
  duplicate: (panel: LayoutPanel) => void
  remove: (panel: LayoutPanel) => void
  toggleResponsive: (panel: LayoutPanel) => void
}

export function usePanelLayoutActions(dashboardId: string): PanelLayoutActions {
  const { mutateAsync } = useQuickChange(dashboardId)
  return useMemo(() => {
    const send = (change: QuickChange, failed: string) => {
      mutateAsync(change).then(
        (outcome) => toast.success(saveToast(outcome)),
        (failure: unknown) => toast.error(quickChangeProblem(failure, failed))
      )
    }
    return {
      duplicate: (panel) => {
        const title = panelTitle(panel)
        send(
          {
            summary: `Duplicate "${title}"`,
            show: (spec) => spec,
            patch: (spec) => duplicatePanelPatch(spec, panel),
            acceptEmpty: true,
          },
          `Could not duplicate "${title}".`
        )
      },
      remove: (panel) => {
        const title = panelTitle(panel)
        send(
          {
            summary: `Remove "${title}"`,
            show: (spec) => withoutPanel(spec, panel.id),
            patch: () => removePanelPatch(panel),
          },
          `Could not remove "${title}".`
        )
      },
      toggleResponsive: (panel) => {
        const title = panelTitle(panel)
        const fixed = panel.responsive === false
        send(
          {
            summary: fixed
              ? `Make "${title}" responsive`
              : `Keep the size of "${title}"`,
            show: (spec) => withResponsive(spec, panel.id, fixed),
          },
          `Could not change the size setting of "${title}".`
        )
      },
    }
  }, [mutateAsync])
}

export function RemovePanelDialog({
  panel,
  actions,
  onClose,
}: {
  panel: LayoutPanel
  actions: PanelLayoutActions
  onClose: () => void
}) {
  return (
    <AlertDialog
      open
      onOpenChange={(open) => {
        if (!open) onClose()
      }}
    >
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>Remove "{panelTitle(panel)}"?</AlertDialogTitle>
          <AlertDialogDescription>Saves a new version</AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel>Cancel</AlertDialogCancel>
          <AlertDialogAction
            variant="destructive"
            onClick={() => {
              onClose()
              actions.remove(panel)
            }}
          >
            Remove panel
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  )
}
