import { StatusLabel, type StatusTone } from "@/components/status-label"

import type { CustomAgent, CustomAgentState } from "./queries"

export const customAgentStateText: Record<CustomAgentState, string> = {
  active: "Active",
  paused: "Paused",
  paused_budget: "Paused: budget spent",
  paused_admin: "Paused by an Admin",
  stopped_lost_access: "Stopped: owner lost access",
  unreachable: "Unreachable",
}

export const customAgentTone: Record<CustomAgentState, StatusTone> = {
  active: "ok",
  paused: "none",
  paused_budget: "warning",
  paused_admin: "none",
  stopped_lost_access: "warning",
  unreachable: "warning",
}

export function CustomAgentStatus({ state }: { state: CustomAgentState }) {
  return (
    <StatusLabel tone={customAgentTone[state]}>
      {customAgentStateText[state]}
    </StatusLabel>
  )
}

export const restingText: Partial<Record<CustomAgentState, string>> = {
  paused: "is paused",
  paused_admin: "is paused by an Admin",
  paused_budget: "is paused: its budget is spent",
  stopped_lost_access: "has stopped: its owner lost access",
}

export function takesQuestions(
  agent: Pick<CustomAgent, "may_ask" | "state">
): boolean {
  return agent.may_ask === true && restingText[agent.state] === undefined
}

export function mayDo(
  agent: Pick<CustomAgent, "allowed_actions">,
  action: CustomAgent["allowed_actions"][number]
): boolean {
  return agent.allowed_actions.includes(action)
}

const usd = new Intl.NumberFormat("en-US", {
  style: "currency",
  currency: "USD",
  maximumFractionDigits: 2,
})

export function usdText(amount: number): string {
  return usd.format(amount)
}

export function limitText(amount: number | null): string {
  return amount === null ? "no limit" : usdText(amount)
}

function limitPer(amount: number | null, unit: "run" | "month"): string {
  return amount === null
    ? `${limitText(amount)} per ${unit}`
    : `${limitText(amount)} a ${unit}`
}

function sentenceCase(text: string): string {
  return text.charAt(0).toUpperCase() + text.slice(1)
}

export function runLimitText(costCapUsd: number | null): string {
  return sentenceCase(limitPer(costCapUsd, "run"))
}

export function budgetText(
  costCapUsd: number | null,
  monthlyCapUsd: number | null
): string {
  return `${runLimitText(costCapUsd)}, ${limitPer(monthlyCapUsd, "month")}`
}

export function monthText(
  spentUsd: number,
  monthlyCapUsd: number | null
): string {
  return monthlyCapUsd === null
    ? `${usdText(spentUsd)} this month, no limit`
    : `${usdText(spentUsd)} of ${usdText(monthlyCapUsd)}`
}

export function customAgentLink(id: string) {
  return {
    to: "/agents/custom/$customAgentId",
    params: { customAgentId: id },
  } as const
}

export function customAgentSetupLink(id: string) {
  return {
    to: "/agents/custom/$customAgentId/setup",
    params: { customAgentId: id },
  } as const
}
