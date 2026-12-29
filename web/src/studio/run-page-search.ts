import type { TraceOpening } from "@/chat/thread/thread-view"
import { threadParam } from "@/discussion/thread-param"
import { keepAskedRun } from "@/lib/links"
import { isOneOf } from "@/lib/parse"

const openings = [
  "trace",
  "evidence",
] as const satisfies readonly TraceOpening[]

export type RunPageSearch = {
  tab?: TraceOpening
  about?: string | undefined
}

export function parseRunPageSearch(
  search: Record<string, unknown>
): RunPageSearch {
  return {
    ...(isOneOf(openings, search.tab) ? { tab: search.tab } : {}),
    ...keepAskedRun({ about: threadParam(search.about) }),
  }
}
