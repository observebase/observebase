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
  const words = onlyYou ? "Only you" : "Everyone with access"
  return (
    <span
      title={words}
      className={cn(
        "inline-flex flex-none items-center gap-1 whitespace-nowrap",
        className
      )}
    >
      <Icon aria-hidden="true" className="size-3 flex-none" />
      <span className="@max-[480px]/composer:sr-only">{words}</span>
    </span>
  )
}
