import { queryOptions } from "@tanstack/react-query"

import { api } from "@/api/client"
import { unwrap } from "@/api/errors"
import { serviceKeys, type ServiceListParams } from "@/api/keys"
import type { components } from "@/api/schema.gen"
import { pageOffset } from "@/lib/paging"

type Schemas = components["schemas"]
export type Service = Schemas["Service"]
export type ServiceDetail = Schemas["ServiceDetail"]
export type ServiceNeighbour = Schemas["ServiceNeighbour"]
export type ServiceSource = Schemas["ServiceSource"]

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
