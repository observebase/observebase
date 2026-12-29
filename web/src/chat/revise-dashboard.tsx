import { useQueryClient } from "@tanstack/react-query"
import { LayoutDashboardIcon } from "lucide-react"
import { toast } from "sonner"

import { chatKeys } from "@/api/keys"
import { Button } from "@/components/ui/button"
import type { Place } from "@/conversation/delivery"
import { useRevisionsAsked } from "@/conversation/revisions-asked"
import type { ObservebaseRequest } from "@/observebase/queries"
import { useReviseAnswer } from "@/conversation/use-revise-answer"

export function ReviseDashboard({
  answerId,
  dashboardId,
  place,
  onRevised,
  className,
}: {
  answerId: string
  dashboardId: string
  place: Place
  onRevised?: ((next: ObservebaseRequest) => void) | undefined
  className?: string
}) {
  const queryClient = useQueryClient()
  const asked = useRevisionsAsked((state) => state.findingIds.has(answerId))
  const markAsked = useRevisionsAsked((state) => state.markAsked)
  const dashboard = { kind: "dashboard", id: dashboardId } as const
  const { revise, pending } = useReviseAnswer({
    subject: dashboard,
    place,
    revised: dashboard,
    answerId,
    onSent: async (sent) => {
      if (sent.via === "chat") onRevised?.(sent.request)
      if (place.kind !== "chat" || place.chatId === null) return
      await queryClient.invalidateQueries({
        queryKey: chatKeys.detail(place.chatId),
      })
    },
  })
  async function ask() {
    const result = await revise()
    if (result === true) markAsked(answerId)
    else if (typeof result === "string") toast.error(result)
  }
  return (
    <Button
      type="button"
      size="sm"
      className={className}
      disabled={pending || asked}
      focusableWhenDisabled
      aria-busy={pending}
      onClick={() => void ask()}
    >
      <LayoutDashboardIcon aria-hidden="true" />
      {asked ? "Revision asked for" : "Revise dashboard"}
    </Button>
  )
}
