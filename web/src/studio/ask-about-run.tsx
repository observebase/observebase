import { Link } from "@tanstack/react-router"
import { MessageSquareIcon } from "lucide-react"

import { buttonVariants } from "@/components/ui/button"
import { cn } from "@/lib/utils"

export function AskAboutRun({
  agentId,
  runId,
  beside,
}: {
  agentId: string
  runId: string
  beside?: { chat: string; thread: string } | undefined
}) {
  return (
    <Link
      to="/agents/custom/$customAgentId"
      params={{ customAgentId: agentId }}
      search={{ ...beside, about: runId }}
      className={cn(
        buttonVariants({ variant: "outline", size: "sm" }),
        "self-start"
      )}
    >
      <MessageSquareIcon aria-hidden="true" />
      Ask about this run
    </Link>
  )
}
