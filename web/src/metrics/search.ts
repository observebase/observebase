import { firstString } from "@/lib/search"
import { validChatOrigin, type ChatOrigin } from "@/signals/chat-origin"
import {
  validAsk,
  validObservation,
  validQuery,
  validRange,
  validSaved,
} from "@/logs/search"

export type MetricsMode = "graph" | "table"

export type MetricsSearch = ChatOrigin & {
  q?: string | undefined
  ask?: string | undefined
  from?: string | undefined
  to?: string | undefined
  mode?: "table" | undefined
  observation?: string | undefined
  saved?: string | undefined
}

export const metricsDatasourceTypes = ["prometheus"] as const

export function validateMetricsSearch(
  raw: Record<string, unknown>
): MetricsSearch {
  return {
    q: validQuery(raw.q),
    ask: validAsk(raw.ask),
    ...validRange(raw),
    mode: firstString(raw.mode) === "table" ? "table" : undefined,
    observation: validObservation(raw.observation),
    saved: validSaved(raw.saved),
    ...validChatOrigin(raw),
  }
}

export function modeOf(search: MetricsSearch): MetricsMode {
  return search.mode === "table" ? "table" : "graph"
}

export function searchAfter(
  state: MetricsSearch,
  next: Partial<MetricsSearch>
): MetricsSearch {
  return { ...state, ...next }
}
