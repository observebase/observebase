import { useRef, useState, type ReactNode, type RefObject } from "react"
import { useNavigate } from "@tanstack/react-router"
import { Trash2Icon } from "lucide-react"

import { MoreActions } from "@/components/more-actions"
import {
  DropdownMenuItem,
  DropdownMenuSeparator,
} from "@/components/ui/dropdown-menu"

import { DeleteAgentDialog } from "./delete-agent"
import type { CustomAgentSummary } from "./queries"
import { mayDo } from "./state"

export function AgentMenu({
  agent,
  waiting,
  trigger,
  children,
}: {
  agent: CustomAgentSummary
  waiting?: number
  trigger?: RefObject<HTMLButtonElement | null>
  children?: ReactNode
}) {
  const navigate = useNavigate()
  const ownTrigger = useRef<HTMLButtonElement>(null)
  const button = trigger ?? ownTrigger
  const [deleting, setDeleting] = useState(false)
  const canDelete = mayDo(agent, "delete")
  if (children == null && !canDelete) return null
  return (
    <>
      <MoreActions ref={button} waiting={waiting ?? 0}>
        {children}
        {canDelete ? (
          <>
            {children == null ? null : <DropdownMenuSeparator />}
            <DropdownMenuItem
              variant="destructive"
              onClick={() => setDeleting(true)}
            >
              <Trash2Icon aria-hidden="true" />
              Delete agent
            </DropdownMenuItem>
          </>
        ) : null}
      </MoreActions>
      <DeleteAgentDialog
        agent={agent}
        open={deleting}
        onOpenChange={setDeleting}
        returnFocus={button}
        onDeleted={() => void navigate({ to: "/agents" })}
      />
    </>
  )
}
