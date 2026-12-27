import { roleLabels } from "@/lib/roles"
import { answerOutcome } from "@/observebase/run-words"
import { customAgentLink, usdText } from "@/studio/state"
import { triggerSentence } from "@/studio/trigger-text"

import { agentLink } from "./agent-ref"
import type { AgentKind } from "./agent-list-search"
import type { AgentListItem } from "./queries"

type LastRun = NonNullable<AgentListItem["last_run"]>
type TriggerKind = AgentListItem["triggers"][number]["kind"]

export const agentKindText: Record<AgentKind, string> = {
  builtin: "Built in",
  custom: "Custom",
  mcp: "MCP",
  service_account: "Service account",
  a2a: "A2A",
}

export type SummaryPart = { trigger: TriggerKind | null; text: string }

const dayMonth = new Intl.DateTimeFormat("en-GB", {
  day: "numeric",
  month: "short",
})

export function agentSummary(
  row: AgentListItem,
  folderTitle: (id: string) => string
): SummaryPart[] {
  switch (row.kind) {
    case "builtin":
      return [{ trigger: null, text: "Answers chats, comments and mentions" }]
    case "custom": {
      if (row.trigger_count === 0) {
        return [{ trigger: null, text: "No triggers on" }]
      }
      const parts: SummaryPart[] = row.triggers.map((trigger) => ({
        trigger: trigger.kind,
        text: triggerSentence(trigger, folderTitle),
      }))
      const more = row.trigger_count - row.triggers.length
      return more > 0
        ? [...parts, { trigger: null, text: `+${more} more` }]
        : parts
    }
    case "mcp":
      return row.connected_at === null
        ? []
        : [
            {
              trigger: null,
              text: `Connected ${dayMonth.format(new Date(row.connected_at))}`,
            },
          ]
    case "service_account":
      return [
        {
          trigger: null,
          text:
            row.role === null
              ? "Takes runs"
              : `Takes runs, role ${roleLabels[row.role]}`,
        },
      ]
    case "a2a": {
      const writes =
        row.write_mode === "direct"
          ? "writes directly"
          : row.write_mode === "propose"
            ? "proposes"
            : null
      const text = [row.endpoint_host, writes]
        .filter((part) => part !== null)
        .join(" · ")
      return text === "" ? [] : [{ trigger: null, text }]
    }
  }
}

const resultText: Record<LastRun["result_kind"], string> = {
  none: "Took a run",
  version: "New version",
  partial_version: "Partial version",
  proposal: "Proposal",
  suggestion: "Suggestion",
  observation: answerOutcome(),
  answer: answerOutcome(),
  draft: "Unsaved changes",
}

export function lastRunText(run: LastRun): string {
  switch (run.state) {
    case "queued":
      return "Queued"
    case "running":
      return run.investigation ? "Investigating" : "Running"
    case "canceling":
      return "Stopping"
    case "input_required":
      return "Waiting for an answer"
    case "failed":
      return "Failed"
    case "canceled":
      return "Canceled"
    case "succeeded":
      return resultText[run.result_kind]
  }
}

export function isWorking(row: AgentListItem): boolean {
  return (
    row.presence === "working" ||
    row.last_run?.state === "running" ||
    row.last_run?.state === "canceling"
  )
}

export type MonthSpend =
  | { kind: "none" }
  | { kind: "hidden" }
  | { kind: "unknown" }
  | { kind: "spent"; spent: number; cap: number | null }

export function monthSpend(row: AgentListItem): MonthSpend {
  if (row.kind !== "custom") return { kind: "none" }
  if (row.month_cost_usd === undefined || row.monthly_cap_usd === undefined) {
    return { kind: "hidden" }
  }
  if (row.month_cost_usd === null) {
    return (row.month_unpriced_runs ?? 0) > 0
      ? { kind: "unknown" }
      : { kind: "spent", spent: 0, cap: row.monthly_cap_usd }
  }
  return { kind: "spent", spent: row.month_cost_usd, cap: row.monthly_cap_usd }
}

const wholeDollars = new Intl.NumberFormat("en-US", {
  style: "currency",
  currency: "USD",
  maximumFractionDigits: 0,
})

export function capText(cap: number): string {
  return Number.isInteger(cap) ? wholeDollars.format(cap) : usdText(cap)
}

export function budgetSpent(spent: number, cap: number): boolean {
  return cap <= 0 || spent >= cap
}

export function spentShare(spent: number, cap: number): number {
  if (cap <= 0) return 100
  return Math.min(100, Math.max(0, Math.round((spent / cap) * 100)))
}

export function rowLink(row: AgentListItem, studio: boolean) {
  switch (row.kind) {
    case "builtin":
      return studio ? agentLink({ kind: "observer" }) : null
    case "custom":
    case "a2a":
      return studio ? customAgentLink(row.id) : null
    case "mcp":
      return row.grant_id === null
        ? null
        : agentLink({ kind: "mcp", id: row.grant_id })
    case "service_account":
      return row.service_account_id === null
        ? null
        : agentLink({ kind: "service_account", id: row.service_account_id })
  }
}
