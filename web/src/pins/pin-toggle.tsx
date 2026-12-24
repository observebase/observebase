import { useQuery, useQueryClient } from "@tanstack/react-query"
import { PinIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { DropdownMenuItem } from "@/components/ui/dropdown-menu"
import { latestDashboardQuery } from "@/dashboards/queries"
import { cn } from "@/lib/utils"

import { usePinMutation, usePins } from "./queries"

function usePinDashboard(dashboardId: string) {
  const queryClient = useQueryClient()
  const dashboard = useQuery(latestDashboardQuery(queryClient, dashboardId))
    .data?.dashboard
  const pins = usePins()
  const mutation = usePinMutation()
  const pinned = pins.data?.some((pin) => pin.id === dashboardId) ?? false
  return {
    pinned,
    label: pinned ? "Unpin from sidebar" : "Pin to sidebar",
    disabled: dashboard === undefined || pins.data === undefined,
    toggle: () => {
      if (dashboard === undefined) return
      mutation.mutate({
        target: {
          id: dashboardId,
          title: dashboard.title,
          folder_id: dashboard.folder.id,
          folder_title: dashboard.folder.title,
        },
        pinned: !pinned,
      })
    },
  }
}

function PinMark({ pinned }: { pinned: boolean }) {
  return (
    <PinIcon
      aria-hidden="true"
      className={cn("size-4", pinned && "fill-current")}
    />
  )
}

export function PinToggle({ dashboardId }: { dashboardId: string }) {
  const pin = usePinDashboard(dashboardId)
  return (
    <Button
      size="icon"
      aria-pressed={pin.pinned}
      aria-label={pin.label}
      title={pin.label}
      disabled={pin.disabled}
      onClick={pin.toggle}
    >
      <PinMark pinned={pin.pinned} />
    </Button>
  )
}

export function PinItem({ dashboardId }: { dashboardId: string }) {
  const pin = usePinDashboard(dashboardId)
  return (
    <DropdownMenuItem disabled={pin.disabled} onClick={pin.toggle}>
      <PinMark pinned={pin.pinned} />
      {pin.label}
    </DropdownMenuItem>
  )
}
