import type { ReactNode, Ref } from "react"
import { EllipsisIcon } from "lucide-react"

import { pendingPaneHeading } from "@/components/dock/dock-focus"
import { Button } from "@/components/ui/button"
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu"
import { focusMovedOutOfMenu } from "@/lib/focus"

export function MoreActions({
  id,
  ref,
  label = "More actions",
  size = "icon",
  waiting = 0,
  children,
}: {
  id?: string
  ref?: Ref<HTMLButtonElement> | undefined
  label?: string
  size?: "icon" | "icon-sm"
  waiting?: number
  children: ReactNode
}) {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        {...(id === undefined ? {} : { id })}
        render={
          <Button
            ref={ref}
            size={size}
            className="relative narrow:size-11"
            aria-label={waiting > 0 ? `${label}, ${waiting} waiting` : label}
            title={label}
          />
        }
      >
        <EllipsisIcon aria-hidden="true" />
        {waiting > 0 ? (
          <span
            aria-hidden="true"
            className="absolute top-1 right-1 size-1.5 rounded-full bg-primary"
          />
        ) : null}
      </DropdownMenuTrigger>
      <DropdownMenuContent
        align="end"
        className="min-w-max"
        finalFocus={() =>
          pendingPaneHeading() ??
          !focusMovedOutOfMenu(document.activeElement, document.body)
        }
      >
        {children}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
