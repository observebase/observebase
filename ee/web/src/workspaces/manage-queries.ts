import {
  queryOptions,
  useIsMutating,
  useMutation,
  useQueryClient,
} from "@tanstack/react-query"

import { installApi } from "@/api/client"
import { type ProblemTexts, unwrap } from "@/api/errors"
import { installKeys, myWorkspaceKeys } from "@/api/keys"
import type { components } from "@/api/schema.gen"
import { followCursor } from "@/lib/follow-cursor"
import { pageOffset, type PageSize } from "@/lib/paging"
import type { Role } from "@/lib/roles"

export type Workspace = components["schemas"]["Workspace"]
export type WorkspaceMember = components["schemas"]["WorkspaceMember"]
export type InstallUser = components["schemas"]["InstallUser"]

const pageSize = 100
const maxPages = 100

export function workspacesQuery() {
  return queryOptions({
    queryKey: installKeys.workspaces(),
    queryFn: ({ signal }) =>
      followCursor(
        (cursor) =>
          installApi
            .GET("/workspaces", {
              params: {
                query: {
                  limit: pageSize,
                  ...(cursor === undefined ? {} : { cursor }),
                },
              },
              signal,
            })
            .then(unwrap)
            .then((page) => ({
              items: page.workspaces,
              next: page.next_cursor,
            })),
        maxPages
      ),
    retry: false,
  })
}

export function workspacesPageQuery(page: number, size: number) {
  return queryOptions({
    queryKey: installKeys.workspacesPage(page, size),
    queryFn: ({ signal }) =>
      installApi
        .GET("/workspaces", {
          params: { query: { limit: size, offset: (page - 1) * size } },
          signal,
        })
        .then(unwrap),
    placeholderData: (previous) => previous,
    retry: false,
  })
}

export function workspaceMembersQuery(workspaceId: string) {
  return queryOptions({
    queryKey: installKeys.members(workspaceId),
    queryFn: ({ signal }) =>
      followCursor(
        (cursor) =>
          installApi
            .GET("/workspaces/{id}/members", {
              params: {
                path: { id: workspaceId },
                query: {
                  limit: pageSize,
                  ...(cursor === undefined ? {} : { cursor }),
                },
              },
              signal,
            })
            .then(unwrap)
            .then((page) => ({
              items: page.members,
              next: page.next_cursor,
            })),
        maxPages
      ),
  })
}

export function workspaceMembersPageQuery(
  workspaceId: string,
  page: number,
  pageSize: PageSize
) {
  return queryOptions({
    queryKey: installKeys.membersPage(workspaceId, page, pageSize),
    queryFn: ({ signal }) =>
      installApi
        .GET("/workspaces/{id}/members", {
          params: {
            path: { id: workspaceId },
            query: { limit: pageSize, offset: pageOffset(page, pageSize) },
          },
          signal,
        })
        .then(unwrap),
    placeholderData: (previous) => previous,
  })
}

export function installUsersQuery() {
  return queryOptions({
    queryKey: installKeys.users(),
    queryFn: ({ signal }) =>
      followCursor(
        (cursor) =>
          installApi
            .GET("/install/users", {
              params: {
                query: {
                  limit: pageSize,
                  ...(cursor === undefined ? {} : { cursor }),
                },
              },
              signal,
            })
            .then(unwrap)
            .then((page) => ({ items: page.users, next: page.next_cursor })),
        maxPages
      ),
    staleTime: 30_000,
  })
}

function useRefreshAfter() {
  const queryClient = useQueryClient()
  return () =>
    Promise.all([
      queryClient.invalidateQueries({ queryKey: installKeys.all }),
      queryClient.invalidateQueries({ queryKey: myWorkspaceKeys.list() }),
    ])
}

export function useCreateWorkspace() {
  const refresh = useRefreshAfter()
  return useMutation({
    mutationFn: (body: { name: string; slug: string }) =>
      installApi.POST("/workspaces", { body }).then(unwrap),
    onSettled: refresh,
  })
}

export function useUpdateWorkspace() {
  const refresh = useRefreshAfter()
  return useMutation({
    mutationKey: installKeys.workspaceChanges(),
    mutationFn: ({
      id,
      ...body
    }: {
      id: string
      name?: string
      state?: "active" | "suspended"
    }) =>
      installApi
        .PATCH("/workspaces/{id}", { params: { path: { id } }, body })
        .then(unwrap),
    onSettled: refresh,
  })
}

export function useDeleteWorkspace() {
  const refresh = useRefreshAfter()
  return useMutation({
    mutationKey: installKeys.workspaceChanges(),
    mutationFn: (id: string) =>
      installApi
        .DELETE("/workspaces/{id}", { params: { path: { id } } })
        .then(unwrap),
    onSettled: refresh,
  })
}

export function useWorkspaceChanging(): boolean {
  return useIsMutating({ mutationKey: installKeys.workspaceChanges() }) > 0
}

export function useSetMember(workspaceId: string) {
  const refresh = useRefreshAfter()
  return useMutation({
    mutationFn: ({ userId, role }: { userId: string; role: Role }) =>
      installApi
        .PUT("/workspaces/{id}/members/{user_id}", {
          params: { path: { id: workspaceId, user_id: userId } },
          body: { role },
        })
        .then(unwrap),
    onSettled: refresh,
  })
}

export function useRemoveMember(workspaceId: string) {
  const refresh = useRefreshAfter()
  return useMutation({
    mutationFn: (userId: string) =>
      installApi
        .DELETE("/workspaces/{id}/members/{user_id}", {
          params: { path: { id: workspaceId, user_id: userId } },
        })
        .then(unwrap),
    onSettled: refresh,
  })
}

export const workspaceProblems: ProblemTexts = {
  codes: {
    slug_taken: "Another workspace has this address. Pick another.",
    first_workspace: "The first workspace cannot be suspended or deleted.",
    invalid_transition:
      "This workspace changed state since the page loaded. Reload to see it.",
  },
  notFound: "This workspace no longer exists.",
}

export const memberProblems: ProblemTexts = {
  codes: {
    role_locked:
      "This role comes from a setting or a group, and the next sign-in would set it again.",
    last_admin: "At least one active Admin must remain in this workspace.",
    workspace_deleting: "This workspace is being deleted.",
  },
  notFound: "This user or workspace no longer exists.",
}
