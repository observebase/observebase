import { useQuery } from "@tanstack/react-query"

import { api } from "@/api/client"
import { unwrap } from "@/api/errors"
import { dashboardKeys } from "@/api/keys"
import type { components } from "@/api/schema.gen"
import { useDashboardLiveSince } from "@/dashboards/live/live-streams"
import { followCursor } from "@/lib/follow-cursor"

export type Revision = components["schemas"]["Revision"]
export type RevisionStatusValue = Revision["status"]

export const maxPromptLength = 4000

const pageSize = 50
const safetyPollMs = 5000

export function isActive(status: RevisionStatusValue): boolean {
  return status === "queued" || status === "running"
}

function mayMissChange(readAt: number, liveSince: number | undefined) {
  return liveSince === undefined || readAt < liveSince + safetyPollMs
}

export function useRevisions(id: string, { enabled = true } = {}) {
  const liveSince = useDashboardLiveSince(id)
  return useQuery({
    enabled,
    queryKey: dashboardKeys.revisions(id),
    queryFn: ({ signal }) =>
      followCursor((cursor) =>
        api
          .GET("/dashboards/{id}/revisions", {
            params: {
              path: { id },
              query: {
                limit: pageSize,
                ...(cursor === undefined ? {} : { cursor }),
              },
            },
            signal,
          })
          .then(unwrap)
          .then((body) => ({
            items: body.revisions,
            next: body.next_cursor ?? null,
          }))
      ),
    refetchInterval: ({ state }) =>
      state.data?.some((revision) => isActive(revision.status)) &&
      mayMissChange(state.dataUpdatedAt, liveSince)
        ? safetyPollMs
        : false,
  })
}
