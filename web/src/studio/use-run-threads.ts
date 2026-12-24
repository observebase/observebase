import { useInfiniteQuery } from "@tanstack/react-query"

import { customAgentRunThreadsQuery, type RunThread } from "./queries"

export function useRunThreads(agentId: string) {
  const query = useInfiniteQuery(customAgentRunThreadsQuery(agentId, "all"))
  const threads: RunThread[] = (query.data?.pages ?? []).flatMap(
    (page) => page.threads
  )
  return { query, threads }
}
