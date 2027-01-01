import type { components } from "@/api/schema.gen"
import type { StatusTone } from "@/components/status-label"
import { validatePagingSearch, type PagingSearch } from "@/lib/paging"
import { isOneOf } from "@/lib/parse"

export type Alert = components["schemas"]["Alert"]
export type AlertVerdict = components["schemas"]["AlertVerdict"]
export type AlertStateFilter = Alert["state"] | "all"
export type AlertsSearch = PagingSearch & {
  state?: Exclude<AlertStateFilter, "firing"> | undefined
}

export const stateFilters: { value: AlertStateFilter; label: string }[] = [
  { value: "firing", label: "Firing" },
  { value: "resolved", label: "Resolved" },
  { value: "all", label: "All" },
]

export function parseAlertsSearch(
  search: Record<string, unknown>
): AlertsSearch {
  return {
    state: isOneOf(["resolved", "all"] as const, search.state)
      ? search.state
      : undefined,
    ...validatePagingSearch(search),
  }
}

export function isStateFilter(value: unknown): value is AlertStateFilter {
  return stateFilters.some((filter) => filter.value === value)
}

export function alertStatus(alert: Pick<Alert, "state" | "severity">): {
  tone: StatusTone
  label: string
} {
  if (alert.state === "resolved") return { tone: "ok", label: "Resolved" }
  return {
    tone: alert.severity === "critical" ? "critical" : "warning",
    label: "Firing",
  }
}

export const verdictStatus: Record<
  AlertVerdict["verdict"],
  { tone: StatusTone; label: string }
> = {
  act_now: { tone: "critical", label: "Act now" },
  act_later: { tone: "warning", label: "Act later" },
  fix_alert: { tone: "none", label: "Fix the alert" },
}

export const recoveryStatus: Record<
  NonNullable<Alert["recovery"]>["result"],
  { tone: StatusTone; label: string }
> = {
  pending: { tone: "none", label: "Due" },
  recovered: { tone: "ok", label: "Recovered" },
  not_recovered: { tone: "critical", label: "Not recovered" },
  unknown: { tone: "warning", label: "Unknown" },
}

export const emptyTitles: Record<AlertStateFilter, string> = {
  firing: "No alerts are firing.",
  resolved: "No resolved alerts.",
  all: "No alerts yet.",
}

export function alertmanagerConfig(url: string): string {
  return [
    "receivers:",
    "  - name: observebase",
    "    webhook_configs:",
    `      - url: ${url}`,
    "        http_config:",
    "          authorization:",
    "            type: Bearer",
    "            credentials_file: /etc/alertmanager/observebase-key",
  ].join("\n")
}
