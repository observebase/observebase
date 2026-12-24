import type { Instance } from "@/api/instance"
import type { components } from "@/api/schema.gen"
import { costText } from "@/agents/stats"
import { domainList } from "@/users/sign-in-policy"

const providerNames: Record<string, string> = {
  anthropic: "Anthropic",
  openai: "OpenAI-compatible",
  replay: "Replay",
}

const effortNames: Record<string, string> = {
  xhigh: "Extra high",
}

const effortNotes: Record<string, string> = {
  low: "Quick and cheapest.",
  medium: "Balanced speed and depth.",
  high: "Thinks longer on each step.",
  xhigh: "For hard problems.",
  max: "Deepest and slowest.",
}

export function providerName(provider: string | null): string {
  if (provider === null) return "Not set"
  return providerNames[provider] ?? provider
}

export function effortName(effort: string | null): string {
  if (effort === null) return "Not used by this provider"
  return effortNames[effort] ?? effort.charAt(0).toUpperCase() + effort.slice(1)
}

export function effortNote(effort: string): string | null {
  return effortNotes[effort] ?? null
}

function plural(count: number, unit: string): string {
  return `${count} ${unit}${count === 1 ? "" : "s"}`
}

export function sessionLength(seconds: number): string {
  if (seconds % 86400 === 0) return plural(seconds / 86400, "day")
  if (seconds % 3600 === 0) return plural(seconds / 3600, "hour")
  if (seconds % 60 === 0) return plural(seconds / 60, "minute")
  const parts = [
    { count: Math.floor(seconds / 86400), unit: "day" },
    { count: Math.floor((seconds % 86400) / 3600), unit: "hour" },
    { count: Math.floor((seconds % 3600) / 60), unit: "minute" },
    { count: seconds % 60, unit: "second" },
  ]
  return parts
    .filter((part) => part.count > 0)
    .map((part) => plural(part.count, part.unit))
    .join(" ")
}

export function domainsText(
  instance: Pick<Instance, "allowed_email_domains" | "any_email_domain">
): string {
  if (instance.any_email_domain) return "Any domain"
  const domains = domainList(instance.allowed_email_domains)
  return domains.length === 0 ? "Not set" : domains.join(", ")
}

export function dailySpendText(
  agent: Pick<
    components["schemas"]["AgentInfo"],
    "today_cost_usd" | "daily_max_cost_usd"
  >
): string | null {
  if (agent.today_cost_usd === null) return null
  const spent = costText(agent.today_cost_usd)
  return agent.daily_max_cost_usd === null
    ? `${spent} since midnight UTC, no daily limit`
    : `${spent} of ${costText(agent.daily_max_cost_usd)} since midnight UTC`
}
