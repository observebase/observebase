import type { components } from "@/api/schema.gen"
import type { StatusTone } from "@/components/status-label"
import { countText } from "@/lib/text"
import { isActive } from "@/revisions/queries"

export type RepairItem = components["schemas"]["RepairItem"]
type RepairsQueued = components["schemas"]["RepairsQueued"]

export type RepairState = {
  tone: StatusTone | null
  label: string | null
  canRepair: boolean
  reason: string | null
}

const labels: Record<
  NonNullable<RepairItem["repair"]>["status"],
  { tone: StatusTone; label: string }
> = {
  queued: { tone: "running", label: "Repair queued" },
  running: { tone: "running", label: "Repairing" },
  succeeded: { tone: "ok", label: "Repair proposed" },
  failed: { tone: "critical", label: "Repair failed" },
}

function blockedReason(
  item: RepairItem,
  agentAvailable: boolean
): string | null {
  if (!agentAvailable) return "No agent is configured"
  if (item.repair && isActive(item.repair.status)) {
    return "A repair is already queued or running"
  }
  if (item.unverified_panels + item.unverified_variables === 0) {
    return "Placeholders are replaced by hand; the agent does not edit them"
  }
  return null
}

export function repairState(
  item: RepairItem,
  agentAvailable: boolean
): RepairState {
  const shown = item.repair ? labels[item.repair.status] : null
  const reason = blockedReason(item, agentAvailable)
  return {
    tone: shown?.tone ?? null,
    label: shown?.label ?? null,
    canRepair: reason === null,
    reason,
  }
}

export function repairAllReason(
  items: RepairItem[],
  total: number,
  agentAvailable: boolean
): string | null {
  if (!agentAvailable) return "No agent is configured"
  if (total === 0) return "No imported dashboard needs a repair"
  const wholeList = items.length >= total
  if (wholeList && !items.some((item) => repairState(item, true).canRepair)) {
    return "Nothing in this list is for the agent to repair"
  }
  return null
}

export function anyActive(items: RepairItem[]): boolean {
  return items.some(
    (item) => item.repair !== null && isActive(item.repair.status)
  )
}

function count(n: number, one: string, many: string): string {
  return `${countText(n)} ${n === 1 ? one : many}`
}

export function unverifiedText(item: RepairItem): string {
  const parts = []
  if (item.unverified_panels > 0) {
    parts.push(count(item.unverified_panels, "panel", "panels"))
  }
  if (item.unverified_variables > 0) {
    parts.push(count(item.unverified_variables, "variable", "variables"))
  }
  return parts.length === 0 ? "None" : parts.join(", ")
}

export function placeholdersText(item: RepairItem): string {
  return item.placeholder_panels > 0
    ? count(item.placeholder_panels, "panel", "panels")
    : "None"
}

export function outcomeLines(outcome: RepairsQueued): string[] {
  const other = outcome.skipped.length
  const lines = [
    outcome.queued.length === 0
      ? "No repairs queued"
      : `Queued ${count(outcome.queued.length, "repair", "repairs")}`,
  ]
  if (other > 0) {
    lines.push(
      `Skipped ${other}: already queued or running, or nothing the agent can repair`
    )
  }
  return lines
}
