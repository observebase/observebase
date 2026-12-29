import { useEffect } from "react"
import {
  queryOptions,
  skipToken,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query"

import { api } from "@/api/client"
import { unwrap } from "@/api/errors"
import { dashboardKeys, folderKeys, grafanaKeys, repairKeys } from "@/api/keys"
import type { components } from "@/api/schema.gen"
import { followCursor } from "@/lib/follow-cursor"

import type { ConnectionInput } from "./connection-problems"

export type GrafanaConnection = components["schemas"]["GrafanaConnection"]
type GrafanaConnectionList = components["schemas"]["GrafanaConnectionList"]
export type GrafanaFolder = components["schemas"]["GrafanaFolder"]
export type GrafanaImport = components["schemas"]["GrafanaImport"]
export type StartImportBody = components["schemas"]["StartGrafanaImportRequest"]

const syncPollMs = 3000
const folderPageSize = 250
const folderPageLimit = 100
const listsChangedByImport = [
  grafanaKeys.connections(),
  repairKeys.all,
  dashboardKeys.list(),
  folderKeys.all,
]

export function connectionsPageQuery(page: number, pageSize: number) {
  return queryOptions({
    queryKey: grafanaKeys.connectionsPage(page, pageSize),
    queryFn: ({ signal }) =>
      api
        .GET("/grafana", {
          params: { query: { limit: pageSize, offset: (page - 1) * pageSize } },
          signal,
        })
        .then(unwrap),
    placeholderData: (previous) => previous,
  })
}

export function useCreateConnection() {
  const queryClient = useQueryClient()
  return useMutation({
    gcTime: 0,
    mutationFn: async (input: ConnectionInput) => {
      const created = await api.POST("/grafana", { body: input }).then(unwrap)
      return api
        .POST("/grafana/{id}/test", { params: { path: { id: created.id } } })
        .then(unwrap)
        .catch(() => created)
    },
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: grafanaKeys.connections() }),
  })
}

export function useUpdateConnection() {
  const queryClient = useQueryClient()
  return useMutation({
    gcTime: 0,
    mutationFn: async ({
      id,
      body,
    }: {
      id: string
      body: Partial<ConnectionInput>
    }) => {
      const updated = await api
        .PATCH("/grafana/{id}", { params: { path: { id } }, body })
        .then(unwrap)
      return api
        .POST("/grafana/{id}/test", { params: { path: { id } } })
        .then(unwrap)
        .catch(() => updated)
    },
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: grafanaKeys.connections() }),
  })
}

export function useTestConnection() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (id: string) =>
      api.POST("/grafana/{id}/test", { params: { path: { id } } }).then(unwrap),
    onSuccess: (tested) =>
      queryClient.setQueriesData<GrafanaConnectionList>(
        { queryKey: grafanaKeys.connections() },
        (list) =>
          list && {
            ...list,
            connections: list.connections.map((connection) =>
              connection.id === tested.id ? tested : connection
            ),
          }
      ),
  })
}

export function useDeleteConnection() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (id: string) =>
      api.DELETE("/grafana/{id}", { params: { path: { id } } }).then(unwrap),
    onSettled: () =>
      queryClient.invalidateQueries({ queryKey: grafanaKeys.connections() }),
  })
}

export function grafanaFoldersQuery(connectionId: string | null) {
  return queryOptions({
    queryKey: grafanaKeys.folders(connectionId ?? ""),
    queryFn:
      connectionId === null
        ? skipToken
        : ({ signal }) =>
            followCursor(
              (cursor) =>
                api
                  .GET("/grafana/{id}/folders", {
                    params: {
                      path: { id: connectionId },
                      query: {
                        limit: folderPageSize,
                        ...(cursor === undefined ? {} : { cursor }),
                      },
                    },
                    signal,
                  })
                  .then(unwrap)
                  .then((page) => ({
                    items: page.folders,
                    next: page.next_cursor,
                  })),
              folderPageLimit
            ),
    retry: false,
  })
}

export function grafanaDatasourcesQuery(connectionId: string | null) {
  return queryOptions({
    queryKey: grafanaKeys.datasources(connectionId ?? ""),
    queryFn:
      connectionId === null
        ? skipToken
        : ({ signal }) =>
            api
              .GET("/grafana/{id}/datasources", {
                params: { path: { id: connectionId } },
                signal,
              })
              .then(unwrap),
    retry: false,
  })
}

export function useStartImport() {
  return useMutation({
    mutationFn: ({
      connectionId,
      body,
    }: {
      connectionId: string
      body: StartImportBody
    }) =>
      api
        .POST("/grafana/{id}/imports", {
          params: { path: { id: connectionId } },
          body,
        })
        .then(unwrap),
  })
}

export function useCancelImport(connectionId: string, syncId: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: () =>
      api
        .POST("/grafana/{id}/imports/{sync_id}/cancel", {
          params: { path: { id: connectionId, sync_id: syncId } },
        })
        .then(unwrap),
    onSuccess: (sync) =>
      queryClient.setQueryData(grafanaKeys.sync(connectionId, syncId), sync),
    onError: () =>
      void queryClient.invalidateQueries({
        queryKey: grafanaKeys.sync(connectionId, syncId),
      }),
  })
}

export function useImportSync(connectionId: string, syncId: string) {
  const queryClient = useQueryClient()
  const query = useQuery({
    queryKey: grafanaKeys.sync(connectionId, syncId),
    queryFn: ({ signal }) =>
      api
        .GET("/grafana/{id}/imports/{sync_id}", {
          params: { path: { id: connectionId, sync_id: syncId } },
          signal,
        })
        .then(unwrap),
    retry: false,
    refetchInterval: (current) =>
      current.state.data?.status === "running" ? syncPollMs : false,
  })
  const finished = query.data !== undefined && query.data.status !== "running"
  useEffect(() => {
    if (!finished) return
    for (const queryKey of listsChangedByImport) {
      void queryClient.invalidateQueries({ queryKey })
    }
  }, [finished, queryClient])
  return query
}
