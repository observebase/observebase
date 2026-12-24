import {
  queryOptions,
  useMutation,
  useQueryClient,
  type QueryClient,
} from "@tanstack/react-query"

import { api } from "@/api/client"
import { unwrap } from "@/api/errors"
import { modelProviderKeys, observebaseKeys } from "@/api/keys"
import type { components } from "@/api/schema.gen"

export type ModelProvider = components["schemas"]["ModelProvider"]
export type ModelProviderList = components["schemas"]["ModelProviderList"]
export type FetchedModelList = components["schemas"]["FetchedModelList"]
export type ProviderKind = ModelProvider["kind"]
export type CreateProviderBody =
  components["schemas"]["CreateModelProviderRequest"]
export type UpdateProviderBody =
  components["schemas"]["UpdateModelProviderRequest"]

export function modelProvidersQuery() {
  return queryOptions({
    queryKey: modelProviderKeys.list(),
    queryFn: ({ signal }) =>
      api.GET("/model-providers", { signal }).then(unwrap),
  })
}

function refresh(queryClient: QueryClient) {
  return Promise.all([
    queryClient.invalidateQueries({ queryKey: modelProviderKeys.all }),
    queryClient.invalidateQueries({ queryKey: observebaseKeys.models() }),
    queryClient.invalidateQueries({ queryKey: observebaseKeys.agent() }),
  ])
}

export function useCreateProvider() {
  const queryClient = useQueryClient()
  return useMutation({
    gcTime: 0,
    mutationFn: (body: CreateProviderBody) =>
      api.POST("/model-providers", { body }).then(unwrap),
    onSuccess: () => refresh(queryClient),
  })
}

export function useUpdateProvider() {
  const queryClient = useQueryClient()
  return useMutation({
    gcTime: 0,
    mutationFn: ({ id, body }: { id: string; body: UpdateProviderBody }) =>
      api
        .PATCH("/model-providers/{id}", { params: { path: { id } }, body })
        .then(unwrap),
    onSuccess: () => refresh(queryClient),
  })
}

export function useRefreshModelLists() {
  const queryClient = useQueryClient()
  return useMutation({
    gcTime: 0,
    mutationFn: () => api.POST("/model-providers/refresh").then(unwrap),
    onSettled: () => refresh(queryClient),
  })
}

export function useSetHiddenModels() {
  const queryClient = useQueryClient()
  return useMutation({
    gcTime: 0,
    mutationFn: ({ target, models }: { target: string; models: string[] }) =>
      api
        .PUT("/model-providers/{id}/hidden-models", {
          params: { path: { id: target } },
          body: { models },
        })
        .then(unwrap),
    onSettled: () => refresh(queryClient),
  })
}

export function useDeleteProvider() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (id: string) =>
      api
        .DELETE("/model-providers/{id}", { params: { path: { id } } })
        .then(unwrap),
    onSettled: () => refresh(queryClient),
  })
}

export function useSetDefaultModel() {
  const queryClient = useQueryClient()
  return useMutation({
    gcTime: 0,
    mutationFn: (model: string | null) =>
      api
        .PUT("/model-providers/default-model", { body: { model } })
        .then(unwrap),
    onSettled: () => refresh(queryClient),
  })
}
