import type { ThreadTab } from "@/chat/thread/thread-model"
import { threadParam } from "@/discussion/thread-param"
import { keepAskedRun } from "@/lib/links"
import { isOneOf } from "@/lib/parse"

const keptTabs = ["trace", "evidence"] as const satisfies readonly ThreadTab[]

export type RunPageSearch = {
  tab?: (typeof keptTabs)[number]
  about?: string | undefined
}

export function parseRunPageSearch(
  search: Record<string, unknown>
): RunPageSearch {
  return {
    ...(isOneOf(keptTabs, search.tab) ? { tab: search.tab } : {}),
    ...keepAskedRun({ about: threadParam(search.about) }),
  }
}

export function runPageSearchOf(tab: ThreadTab): RunPageSearch {
  return tab === "thread" ? {} : { tab }
}
