import { CircleXIcon } from "lucide-react"

import { Badge } from "@/components/ui/badge"

import type { InboxReason } from "./inbox-item"
import { reasonLabel } from "./inbox-item"

export function ReasonChip({ reason }: { reason: InboxReason }) {
  const failed = reason === "run_failed"
  return (
    <Badge
      variant={failed ? "critical" : "muted"}
      className="h-5 text-11 leading-4"
    >
      {failed ? <CircleXIcon aria-hidden="true" /> : null}
      {reasonLabel(reason)}
    </Badge>
  )
}
