import { useEffect, useRef } from "react"
import { useQueryClient } from "@tanstack/react-query"

import { dashboardKeys, answerKeys, observebaseKeys } from "@/api/keys"

type Settling = {
  active: boolean
  status: "queued" | "running" | "succeeded" | "failed"
  dashboardId: string | null
}

export function useSettledRefresh({ active, status, dashboardId }: Settling) {
  const queryClient = useQueryClient()
  const wasActive = useRef(active)
  useEffect(() => {
    if (wasActive.current && !active) {
      void queryClient.invalidateQueries({
        queryKey: observebaseKeys.mineAll(),
      })
      if (status === "succeeded") {
        void queryClient.invalidateQueries({ queryKey: dashboardKeys.list() })
      }
      if (dashboardId !== null) {
        void queryClient.invalidateQueries({
          queryKey: dashboardKeys.revisions(dashboardId),
        })
        void queryClient.invalidateQueries({
          queryKey: dashboardKeys.latest(dashboardId),
        })
        if (status === "succeeded") {
          void queryClient.invalidateQueries({
            queryKey: answerKeys.savedOnDashboard(dashboardId),
          })
        }
      }
    }
    wasActive.current = active
  }, [active, status, dashboardId, queryClient])
}
