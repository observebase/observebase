import { Link } from "@tanstack/react-router"
import { UserIcon, UsersIcon } from "lucide-react"

import { ownerParam, type ServiceOwner } from "./search"

export function OwnerLink({ owner }: { owner: ServiceOwner | null }) {
  if (owner === null) {
    return <span className="text-muted-foreground">No owner</span>
  }
  const Icon = owner.kind === "user" ? UserIcon : UsersIcon
  return (
    <Link
      to="/services"
      search={{ owner: ownerParam(owner) }}
      aria-label={`Services owned by ${owner.name}`}
      title={owner.name}
      className="inline-flex max-w-full min-w-0 items-center gap-1.5 hover:underline"
    >
      <Icon
        aria-hidden="true"
        className="size-3.5 shrink-0 text-muted-foreground"
      />
      <span className="truncate">{owner.name}</span>
    </Link>
  )
}
