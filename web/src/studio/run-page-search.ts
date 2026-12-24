import type { ThreadTab } from "@/chat/thread/thread-model"
import { isOneOf } from "@/lib/parse"

const keptTabs = ["trace", "evidence"] as const satisfies readonly ThreadTab[]

export type RunPageSearch = { tab?: (typeof keptTabs)[number] }

export function parseRunPageSearch(
  search: Record<string, unknown>
): RunPageSearch {
  return isOneOf(keptTabs, search.tab) ? { tab: search.tab } : {}
}

export function runPageSearchOf(tab: ThreadTab): RunPageSearch {
  return tab === "thread" ? {} : { tab }
}
