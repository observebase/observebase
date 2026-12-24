import type { QueryClient } from "@tanstack/react-query"
import { toast } from "sonner"

import { loadProblemText } from "@/api/errors"

import { restoreDashboard } from "./queries"

export function toastDashboardDeleted(
  queryClient: QueryClient,
  dashboard: { id: string; title: string },
  alreadyGone: boolean
) {
  if (alreadyGone) {
    toast.success(`${dashboard.title} was already deleted`)
    return
  }
  async function undo() {
    try {
      await restoreDashboard(queryClient, dashboard.id)
      toast.success(`Restored ${dashboard.title}`)
    } catch (error) {
      toast.error(
        `${dashboard.title} could not be restored: ${loadProblemText(error)}`
      )
    }
  }
  toast.success(`Moved ${dashboard.title} to the trash`, {
    action: { label: "Undo", onClick: () => void undo() },
  })
}
