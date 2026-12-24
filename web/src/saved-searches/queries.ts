import {
  queryOptions,
  useMutation,
  useQueryClient,
} from "@tanstack/react-query"

import { api } from "@/api/client"
import { unwrap } from "@/api/errors"
import { savedSearchKeys, type SavedSearchListParams } from "@/api/keys"
import type { components } from "@/api/schema.gen"
import { pageOffset, type PageSize } from "@/lib/paging"

export type SavedSearch = components["schemas"]["SavedSearch"]
export type CreateSavedSearch =
  components["schemas"]["CreateSavedSearchRequest"]

const pickerLimit = 100

function listQuery(params: SavedSearchListParams) {
  return {
    ...(params.kind === undefined ? {} : { kind: params.kind }),
    ...(params.folderId === undefined ? {} : { folder_id: params.folderId }),
  }
}

export function savedSearchesPageQuery(
  params: SavedSearchListParams,
  page: number,
  pageSize: PageSize
) {
  return queryOptions({
    queryKey: savedSearchKeys.page(params, page, pageSize),
    queryFn: ({ signal }) =>
      api
        .GET("/saved-searches", {
          params: {
            query: {
              ...listQuery(params),
              limit: pageSize,
              offset: pageOffset(page, pageSize),
            },
          },
          signal,
        })
        .then(unwrap),
    staleTime: 15_000,
    placeholderData: (previous) => previous,
  })
}

export function savedSearchesQuery(params: SavedSearchListParams) {
  return queryOptions({
    queryKey: savedSearchKeys.list(params),
    queryFn: ({ signal }) =>
      api
        .GET("/saved-searches", {
          params: {
            query: { ...listQuery(params), limit: pickerLimit },
          },
          signal,
        })
        .then(unwrap),
    staleTime: 15_000,
  })
}

export function useSaveSearch() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (body: CreateSavedSearch) =>
      api.POST("/saved-searches", { body }).then(unwrap),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: savedSearchKeys.all }),
  })
}

export function useRenameSavedSearch(id: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (title: string) =>
      api
        .PATCH("/saved-searches/{id}", {
          params: { path: { id } },
          body: { title },
        })
        .then(unwrap),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: savedSearchKeys.all }),
  })
}

export function useUpdateSavedSearchContent(id: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (
      draft: Pick<CreateSavedSearch, "query" | "filters" | "from" | "to">
    ) =>
      api
        .PATCH("/saved-searches/{id}", {
          params: { path: { id } },
          body: {
            query: draft.query ?? "",
            filters: draft.filters ?? null,
            from: draft.from,
            to: draft.to,
          },
        })
        .then(unwrap),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: savedSearchKeys.all }),
  })
}

export function useMoveSavedSearch(id: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (folderId: string) =>
      api
        .PATCH("/saved-searches/{id}", {
          params: { path: { id } },
          body: { folder_id: folderId },
        })
        .then(unwrap),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: savedSearchKeys.all }),
  })
}

export function useDeleteSavedSearch(id: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: () =>
      api
        .DELETE("/saved-searches/{id}", { params: { path: { id } } })
        .then(unwrap),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: savedSearchKeys.all }),
  })
}
