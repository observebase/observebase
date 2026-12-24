import { StatusLabel } from "@/components/status-label"
import { noModelText } from "@/lib/copy"

import type { ObserverAgent } from "./queries"

export function PowerState({ enabled }: { enabled: boolean }) {
  return enabled ? (
    <span className="text-13 font-medium">
      <StatusLabel tone="ok">On</StatusLabel>
    </span>
  ) : (
    <span className="text-13 text-muted-foreground">Off</span>
  )
}

export function modelLine(agent: ObserverAgent): string {
  return agent.model === null
    ? noModelText
    : [agent.provider, agent.model].filter(Boolean).join(" ")
}
