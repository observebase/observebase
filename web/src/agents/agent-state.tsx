import { cn } from "@/lib/utils"
import { customAgentStateText } from "@/studio/state"

import type { AgentListItem } from "./queries"

type Dot = "ok" | "running" | "warning" | "critical" | "none"

const dotClasses: Record<Dot, string> = {
  ok: "bg-status-ok",
  running: "bg-primary motion-safe:animate-pulse",
  warning: "bg-status-warning",
  critical: "bg-status-critical",
  none: "bg-ghost",
}

const stateDots: Record<AgentListItem["state"], Dot> = {
  active: "ok",
  paused: "none",
  paused_budget: "warning",
  paused_admin: "none",
  stopped_lost_access: "critical",
  unreachable: "warning",
}

export function AgentStateLabel({
  state,
  working,
}: {
  state: AgentListItem["state"]
  working: boolean
}) {
  const running = state === "active" && working
  const dot = running ? "running" : stateDots[state]
  return (
    <span className="inline-flex items-center gap-1.5 whitespace-nowrap">
      <span
        aria-hidden="true"
        data-status={dot}
        className={cn("size-[7px] flex-none rounded-full", dotClasses[dot])}
      />
      <span>{running ? "Running" : customAgentStateText[state]}</span>
    </span>
  )
}
