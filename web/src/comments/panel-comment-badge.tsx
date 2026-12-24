import { MessageSquareIcon } from "lucide-react"

import { withoutKeys } from "@/lib/without-keys"
import { useActivityStore } from "@/activity/activity-store"
import { Button } from "@/components/ui/button"
import { Count } from "@/components/ui/count"
import { useSetDashboardSearch } from "@/dashboards/search"

type Props = {
  panelId: string
  title: string
  count: number
  disabled?: boolean
}

export function PanelCommentBadge({ panelId, title, count, disabled }: Props) {
  const setSearch = useSetDashboardSearch()
  if (count === 0) return null
  return (
    <Button
      variant="ghost"
      className="h-[26px] gap-2 rounded-control px-[7px] text-xs"
      disabled={disabled}
      aria-label={`${count} open ${count === 1 ? "comment" : "comments"} on ${title}`}
      onClick={() => {
        useActivityStore.getState().setOpen(true)
        setSearch((state) => ({
          ...withoutKeys(state, ["edit"]),
          tab: "discussion",
          panel: panelId,
        }))
      }}
    >
      <MessageSquareIcon aria-hidden="true" className="size-3" />
      <Count value={count} place="corner" />
    </Button>
  )
}
