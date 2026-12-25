import {
  queryOptions,
  useMutation,
  useQueryClient,
} from "@tanstack/react-query"

import { api } from "@/api/client"
import { unwrap, type ProblemTexts } from "@/api/errors"
import { serviceKeys, type ServiceListParams } from "@/api/keys"
import type { components } from "@/api/schema.gen"
import { pageOffset } from "@/lib/paging"

type Schemas = components["schemas"]
export type Service = Schemas["Service"]
export type ServiceDetail = Schemas["ServiceDetail"]
export type ServiceNeighbour = Schemas["ServiceNeighbour"]
export type ServiceSource = Schemas["ServiceSource"]
export type ServiceMapData = Schemas["SavedServiceMap"]
export type OwnerChoice = Schemas["ServiceOwnerChoices"]["owners"][number]

export function servicesPageQuery(
  params: ServiceListParams,
  page: number,
  pageSize: number
) {
  return queryOptions({
    queryKey: serviceKeys.page(params, page, pageSize),
    queryFn: ({ signal }) =>
      api
        .GET("/services", {
          params: {
            query: {
              ...(params.q === undefined ? {} : { search: params.q }),
              ...(params.owner === undefined ? {} : { owner: params.owner }),
              limit: pageSize,
              offset: pageOffset(page, pageSize),
            },
          },
          signal,
        })
        .then(unwrap),
    placeholderData: (previous) => previous,
    staleTime: 15_000,
  })
}

export function serviceMapQuery() {
  return queryOptions({
    queryKey: serviceKeys.map(),
    queryFn: ({ signal }) => api.GET("/services/map", { signal }).then(unwrap),
    staleTime: 60_000,
  })
}

export function serviceQuery(id: string) {
  return queryOptions({
    queryKey: serviceKeys.detail(id),
    queryFn: ({ signal }) =>
      api
        .GET("/services/{id}", { params: { path: { id } }, signal })
        .then(unwrap),
    staleTime: 15_000,
  })
}

export function serviceOwnersQuery(search: string) {
  return queryOptions({
    queryKey: serviceKeys.owners(search),
    queryFn: ({ signal }) =>
      api
        .GET("/services/owners", {
          params: { query: search === "" ? {} : { search } },
          signal,
        })
        .then(unwrap),
    placeholderData: (previous) => previous,
    staleTime: 30_000,
  })
}

export function useCreateService() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (body: Schemas["CreateServiceRequest"]) =>
      api.POST("/services", { body }).then(unwrap),
    onSettled: () =>
      queryClient.invalidateQueries({ queryKey: serviceKeys.all }),
  })
}

export function useUpdateService(id: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (body: Schemas["UpdateServiceRequest"]) =>
      api
        .PATCH("/services/{id}", { params: { path: { id } }, body })
        .then(unwrap),
    onSettled: () =>
      queryClient.invalidateQueries({ queryKey: serviceKeys.all }),
  })
}

export function useDeleteService(id: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: () =>
      api.DELETE("/services/{id}", { params: { path: { id } } }).then(unwrap),
    onSuccess: () => {
      queryClient.removeQueries({ queryKey: serviceKeys.detail(id) })
      return queryClient.invalidateQueries({ queryKey: serviceKeys.all })
    },
  })
}

export const serviceProblems: ProblemTexts = {
  codes: {
    service_exists: "A service with this name already exists.",
  },
  notFound: "This service no longer exists.",
}
