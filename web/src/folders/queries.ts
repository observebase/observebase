import {
  queryOptions,
  useMutation,
  useQueryClient,
} from "@tanstack/react-query"

import { api } from "@/api/client"
import { unwrap } from "@/api/errors"
import { dashboardKeys, folderKeys } from "@/api/keys"
import type { components } from "@/api/schema.gen"

import type { PutEntry } from "./grants"

export type Folder = components["schemas"]["Folder"]
export type FolderPermissions = components["schemas"]["FolderPermissions"]

export function foldersQuery() {
  return queryOptions({
    queryKey: folderKeys.list(),
    queryFn: ({ signal }) =>
      api
        .GET("/folders", { signal })
        .then(unwrap)
        .then((body) => body.folders),
    staleTime: 15_000,
  })
}

export function useCreateFolder() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (title: string) =>
      api.POST("/folders", { body: { title } }).then(unwrap),
    onSettled: () =>
      queryClient.invalidateQueries({ queryKey: folderKeys.all }),
  })
}

export function folderQuery(id: string) {
  return queryOptions({
    queryKey: folderKeys.detail(id),
    queryFn: ({ signal }) =>
      api
        .GET("/folders/{id}", { params: { path: { id } }, signal })
        .then(unwrap),
  })
}

export function folderPermissionsQuery(id: string) {
  return queryOptions({
    queryKey: folderKeys.permissions(id),
    queryFn: ({ signal }) =>
      api
        .GET("/folders/{id}/permissions", { params: { path: { id } }, signal })
        .then(unwrap),
  })
}

export function useRenameFolder(id: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (title: string) =>
      api
        .PATCH("/folders/{id}", { params: { path: { id } }, body: { title } })
        .then(unwrap),
    onMutate: async (title) => {
      const { queryKey: listKey } = foldersQuery()
      const { queryKey: detailKey } = folderQuery(id)
      await Promise.all(
        [listKey, detailKey].map((queryKey) =>
          queryClient.cancelQueries({ queryKey, exact: true })
        )
      )
      const list = queryClient.getQueryData(listKey)
      const detail = queryClient.getQueryData(detailKey)
      queryClient.setQueryData(listKey, (folders) =>
        folders?.map((folder) =>
          folder.id === id ? { ...folder, title } : folder
        )
      )
      queryClient.setQueryData(detailKey, (folder) =>
        folder === undefined ? undefined : { ...folder, title }
      )
      return () => {
        queryClient.setQueryData(listKey, list)
        queryClient.setQueryData(detailKey, detail)
      }
    },
    onError: (_error, _title, restore) => restore?.(),
    onSettled: () =>
      Promise.all([
        queryClient.invalidateQueries({ queryKey: folderKeys.all }),
        queryClient.invalidateQueries({ queryKey: dashboardKeys.all }),
      ]),
  })
}

export function useDeleteFolder(id: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: () =>
      api.DELETE("/folders/{id}", { params: { path: { id } } }).then(unwrap),
    onSuccess: () =>
      queryClient.removeQueries({ queryKey: folderKeys.detail(id) }),
    onSettled: () =>
      Promise.all([
        queryClient.invalidateQueries({ queryKey: folderKeys.all }),
        queryClient.invalidateQueries({ queryKey: dashboardKeys.list() }),
      ]),
  })
}

export function useSetFolderPermissions(id: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (body: { entries: PutEntry[]; admins_only?: boolean }) =>
      api
        .PUT("/folders/{id}/permissions", {
          params: { path: { id } },
          body,
        })
        .then(unwrap),
    onSettled: () =>
      Promise.all([
        queryClient.invalidateQueries({ queryKey: folderKeys.all }),
        queryClient.invalidateQueries({ queryKey: dashboardKeys.all }),
      ]),
  })
}
