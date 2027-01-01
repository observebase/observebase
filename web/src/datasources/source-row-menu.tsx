import { useId, useRef } from "react"
import { EllipsisIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"

export function SourceRowMenu({
  label,
  lockedReason = null,
  onEdit,
  onRemove,
}: {
  label: string
  lockedReason?: string | null
  onEdit: (trigger: HTMLElement) => void
  onRemove: (trigger: HTMLElement) => void
}) {
  const reasonId = useId()
  const trigger = useRef<HTMLButtonElement>(null)
  const locked = lockedReason !== null
  const describedBy = locked ? reasonId : undefined

  function act(choose: (trigger: HTMLElement) => void) {
    if (trigger.current !== null) choose(trigger.current)
  }

  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        ref={trigger}
        render={
          <Button
            variant="ghost"
            size="icon-xs"
            aria-label={`More actions for ${label}`}
          />
        }
      >
        <EllipsisIcon aria-hidden="true" />
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="min-w-max">
        <DropdownMenuGroup>
          {locked ? (
            <DropdownMenuLabel id={reasonId} className="max-w-56 font-normal">
              {lockedReason}
            </DropdownMenuLabel>
          ) : null}
          <DropdownMenuItem
            disabled={locked}
            aria-describedby={describedBy}
            onClick={() => act(onEdit)}
          >
            Edit
          </DropdownMenuItem>
          <DropdownMenuItem
            variant="destructive"
            disabled={locked}
            aria-describedby={describedBy}
            onClick={() => act(onRemove)}
          >
            Remove
          </DropdownMenuItem>
        </DropdownMenuGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
