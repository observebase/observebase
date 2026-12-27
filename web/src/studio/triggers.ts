import {
  queryOptions,
  useMutation,
  useQueryClient,
} from "@tanstack/react-query"

import { api } from "@/api/client"
import { unwrap, type ProblemTexts } from "@/api/errors"
import { agentKeys, customAgentKeys } from "@/api/keys"
import type { components } from "@/api/schema.gen"

export type CustomAgentTrigger = components["schemas"]["CustomAgentTrigger"]
export type CustomAgentWake = components["schemas"]["CustomAgentWake"]
export type TriggerBacktest =
  components["schemas"]["CustomAgentTriggerBacktest"]
export type CreateTrigger =
  components["schemas"]["CreateCustomAgentTriggerRequest"]
export type UpdateTrigger =
  components["schemas"]["UpdateCustomAgentTriggerRequest"]

function isWholeTrigger(
  trigger: components["schemas"]["CustomAgentTriggerView"]
): trigger is CustomAgentTrigger {
  return "event" in trigger
}

export function customAgentTriggersQuery(id: string) {
  return queryOptions({
    queryKey: customAgentKeys.triggers(id),
    queryFn: ({ signal }) =>
      api
        .GET("/custom-agents/{id}/triggers", {
          params: { path: { id } },
          signal,
        })
        .then(unwrap)
        .then((body) => body.triggers.filter(isWholeTrigger)),
    staleTime: 5_000,
  })
}

function useRefresh() {
  const queryClient = useQueryClient()
  return () =>
    Promise.all([
      queryClient.invalidateQueries({ queryKey: customAgentKeys.all }),
      queryClient.invalidateQueries({ queryKey: agentKeys.all }),
    ])
}

export function useUpdateTrigger(id: string) {
  const refresh = useRefresh()
  return useMutation({
    mutationFn: ({
      triggerId,
      body,
    }: {
      triggerId: string
      body: UpdateTrigger
    }) =>
      api
        .PATCH("/custom-agents/{id}/triggers/{trigger_id}", {
          params: { path: { id, trigger_id: triggerId } },
          body,
        })
        .then(unwrap),
    onSettled: refresh,
  })
}

export function useDeleteTrigger(id: string) {
  const refresh = useRefresh()
  return useMutation({
    mutationFn: (triggerId: string) =>
      api
        .DELETE("/custom-agents/{id}/triggers/{trigger_id}", {
          params: { path: { id, trigger_id: triggerId } },
        })
        .then(unwrap),
    onSettled: refresh,
  })
}

export const triggerProblems: ProblemTexts = {
  codes: {
    scope_not_readable: "The owner cannot read part of this trigger's scope.",
  },
  notFound: "This trigger or its agent no longer exists.",
}

export function savedAgentText(
  triggers: readonly Pick<CustomAgentTrigger, "state">[]
): string | null {
  const off = triggers.filter((trigger) => trigger.state === "paused").length
  if (off === 0) return null
  if (off === 1 && triggers.length === 1) {
    return "Saved. Its trigger is off - turn it on under Wakes on."
  }
  return `Saved. ${off} of its triggers are off - turn them on under Wakes on.`
}
