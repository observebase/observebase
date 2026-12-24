import { useQueryClient } from "@tanstack/react-query"

import { observebaseKeys } from "@/api/keys"
import { readAgain } from "@/api/read-again"
import { useActivitySubscription } from "@/live/activity-stream"

import { isUnfinishedRun } from "./queries"

export function useRunsLive() {
  const queryClient = useQueryClient()
  useActivitySubscription({
    onEvent: (event) => {
      if (!event.type.startsWith("run.")) return
      void readAgain(queryClient, {
        queryKey: observebaseKeys.request(event.target.id),
        exact: true,
      })
    },
    onGap: () => {
      void readAgain(queryClient, {
        queryKey: observebaseKeys.requests(),
        predicate: (query) => isUnfinishedRun(query.state.data),
      })
    },
  })
}
