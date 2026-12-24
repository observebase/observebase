import { Link, useMatch } from "@tanstack/react-router"
import { CpuIcon, PowerOffIcon } from "lucide-react"

import { useServerOffers } from "@/api/me"
import { buttonVariants } from "@/components/ui/button"
import { noModelText } from "@/lib/copy"
import { roleAtLeast } from "@/lib/roles"
import { cn } from "@/lib/utils"

import { ImportLink } from "./import-link"

export function NoAgentNote() {
  return useServerOffers().builtin_agent ? <NoModelNote /> : <AgentOffNote />
}

export function AgentOffNote() {
  const offersMcp = useServerOffers().mcp_server
  return (
    <div className="flex w-full items-center gap-2.5 rounded-card bg-muted px-3.5 py-2.5 text-13">
      <PowerOffIcon
        aria-hidden="true"
        className="size-3.5 flex-none text-muted-foreground"
      />
      <p className="flex-1">The built-in agent is off.</p>
      {offersMcp ? (
        <Link
          to="/agents"
          search={{ connect: "1" }}
          className="underline underline-offset-3"
        >
          Connect an agent
        </Link>
      ) : null}
    </div>
  )
}

function NoModelNote() {
  const role = useMatch({ from: "/_authed", shouldThrow: false })?.context
    .principal.role
  const admin = role !== undefined && roleAtLeast(role, "admin")
  return (
    <div className="w-full rounded-card border bg-background px-4 py-3.5 text-13">
      <p className="font-medium">{noModelText}.</p>
      {admin ? null : (
        <p className="text-muted-foreground">Only an Admin can connect one.</p>
      )}
      <div className="mt-2 -ml-2.5 flex flex-wrap gap-1">
        {admin ? (
          <Link
            to="/settings"
            hash="agents-and-models"
            className={cn(
              buttonVariants({ variant: "ghost", size: "sm" }),
              "h-8 gap-1.5 text-13 font-normal text-muted-foreground"
            )}
          >
            <CpuIcon aria-hidden="true" />
            Connect a model
          </Link>
        ) : null}
        <ImportLink />
      </div>
    </div>
  )
}
