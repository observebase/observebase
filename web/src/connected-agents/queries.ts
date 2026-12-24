import {
  queryOptions,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query"
import { toast } from "sonner"

import { api } from "@/api/client"
import { unwrap, problemText } from "@/api/errors"
import { agentKeys, grantKeys } from "@/api/keys"
import type { components } from "@/api/schema.gen"

import type { ConnectedAgent, GrantMode, GrantScope } from "./rows"

type GrantPage = components["schemas"]["ConnectedAgentList"]

function grantsQuery(scope: GrantScope, page: number, pageSize: number) {
  return queryOptions({
    queryKey: grantKeys.list(scope, page, pageSize),
    queryFn: ({ signal }) => {
      const request = {
        params: { query: { limit: pageSize, offset: (page - 1) * pageSize } },
        signal,
      }
      return (
        scope === "mine"
          ? api.GET("/me/grants", request)
          : api.GET("/grants", request)
      ).then(unwrap)
    },
    placeholderData: (previous) => previous,
  })
}

export function useMyGrants(page: number, pageSize: number) {
  return useQuery(grantsQuery("mine", page, pageSize))
}

export function useAllGrants(page: number, pageSize: number) {
  return useQuery(grantsQuery("all", page, pageSize))
}

export function useDisconnect(scope: GrantScope) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (id: string) => {
      const params = { params: { path: { id } } }
      return (
        scope === "mine"
          ? api.DELETE("/me/grants/{id}", params)
          : api.DELETE("/grants/{id}", params)
      ).then(unwrap)
    },
    onSettled: () =>
      Promise.all([
        queryClient.invalidateQueries({ queryKey: grantKeys.all }),
        queryClient.invalidateQueries({ queryKey: agentKeys.all }),
      ]),
  })
}

export function useSetGrantMode() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (input: { id: string; mode: GrantMode }) =>
      api
        .PATCH("/me/grants/{id}", {
          params: { path: { id: input.id } },
          body: { mode: input.mode },
        })
        .then(unwrap),
    onSuccess: (grant: ConnectedAgent) =>
      queryClient.setQueriesData<GrantPage>(
        { queryKey: grantKeys.scopeAll("mine") },
        (data) =>
          data === undefined
            ? data
            : {
                ...data,
                grants: data.grants.map((item) =>
                  item.id === grant.id ? grant : item
                ),
              }
      ),
    onError: (error) =>
      toast.error(
        problemText(error, { fallback: "Could not change the mode" })
      ),
    onSettled: () =>
      Promise.all([
        queryClient.invalidateQueries({ queryKey: grantKeys.all }),
        queryClient.invalidateQueries({ queryKey: agentKeys.all }),
      ]),
  })
}
