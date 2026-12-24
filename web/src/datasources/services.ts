import type { LogsSearch } from "@/logs/search"
import { encodePills } from "@/logs/pills"
import type { TraceSearch } from "@/traces/search"

export type ServiceSignal = "logs" | "traces"

function logsServiceFilter(field: string, name: string): string | undefined {
  return encodePills([
    {
      id: "0",
      kind: "is",
      field,
      value: name,
      negate: false,
      pinned: false,
      paused: false,
    },
  ])
}

export function serviceSearch(
  kind: "logs" | "traces",
  field: string,
  name: string
): LogsSearch | TraceSearch {
  if (kind === "traces") return { service: name }
  const f = logsServiceFilter(field, name)
  return f === undefined ? {} : { f }
}
