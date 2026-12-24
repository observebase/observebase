import type { QueryClient } from "@tanstack/react-query"

import { agentInfoQuery } from "@/observebase/queries"

import { datasourcesQuery } from "./queries"

export function prefetchExplorer(queryClient: QueryClient) {
  for (const query of [
    queryClient.query({ ...datasourcesQuery(), staleTime: "static" }),
    queryClient.query({ ...agentInfoQuery(), staleTime: "static" }),
  ]) {
    query.catch(() => undefined)
  }
}
