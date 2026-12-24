import type { QueryClient } from "@tanstack/react-query"
import { redirect } from "@tanstack/react-router"

import { recentSources } from "./datasource-memory"
import { datasourcesQuery } from "./queries"
import {
  browsableSources,
  carriesSearch,
  defaultSource,
  sourcesOf,
  type ExploreKind,
} from "./sources"

const entryRoutes = {
  logs: "/logs/$datasourceUid",
  traces: "/traces/$datasourceUid",
  metrics: "/explore/metrics/$datasourceUid",
} as const

export function exploreEntryBeforeLoad(kind: ExploreKind) {
  const to = entryRoutes[kind]
  return async ({
    search,
    context,
  }: {
    search: Record<string, unknown>
    context: { queryClient: QueryClient }
  }) => {
    if (!carriesSearch(search)) return
    const listed = await context.queryClient
      .query({ ...datasourcesQuery(), staleTime: "static" })
      .catch(() => undefined)
    const target =
      listed === undefined
        ? undefined
        : defaultSource(
            kind,
            browsableSources(kind, sourcesOf(kind, listed)),
            recentSources(kind)
          )
    if (target !== undefined) {
      throw redirect({
        to,
        params: { datasourceUid: target.uid },
        search,
        replace: true,
      })
    }
  }
}
