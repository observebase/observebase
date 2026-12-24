import { LockIcon, UsersIcon } from "lucide-react"

import { cn } from "@/lib/utils"

export function AudienceLabel({
  onlyYou,
  className,
}: {
  onlyYou: boolean
  className?: string
}) {
  const Icon = onlyYou ? LockIcon : UsersIcon
  return (
    <span className={cn("inline-flex items-center gap-1", className)}>
      <Icon aria-hidden="true" className="size-3" />
      {onlyYou ? "Only you" : "Everyone with access"}
    </span>
  )
}
