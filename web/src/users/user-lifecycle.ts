import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query"
import { useRouteContext } from "@tanstack/react-router"

import { api, installApi } from "@/api/client"
import { type ProblemTexts, unwrap } from "@/api/errors"
import { installKeys, userKeys } from "@/api/keys"
import { instanceQuery } from "@/api/instance"
import { base, slugOf } from "@/lib/workspace-base"
import { myWorkspacesQuery } from "@/workspaces/queries"

import type { User } from "./queries"

export type UserAction =
  | "remove_from_workspace"
  | "deactivate"
  | "reactivate"
  | "remove"
  | "grant_superuser"
  | "revoke_superuser"

export type UsersScope = {
  workspace: string | null
  installActions: boolean
  superuser: boolean
}

export function withinReach(user: User, scope: UsersScope): boolean {
  return scope.installActions && (scope.superuser || !user.superuser)
}

function superuserActionsFor(
  user: User,
  signedInId: string,
  scope: UsersScope
): UserAction[] {
  if (!scope.superuser || isDeactivated(user)) return []
  if (!user.superuser) return ["grant_superuser"]
  return user.superuser_source === "manual" && user.id !== signedInId
    ? ["revoke_superuser"]
    : []
}

export function isDeactivated(user: User): boolean {
  return user.deactivated_at !== null
}

function installActionsFor(user: User, signedInId: string): UserAction[] {
  if (isDeactivated(user)) return ["reactivate", "remove"]
  return user.id === signedInId ? [] : ["deactivate"]
}

export function actionsFor(
  user: User,
  signedInId: string,
  scope: UsersScope
): UserAction[] {
  const fromWorkspace: UserAction[] =
    scope.workspace === null || user.id === signedInId || user.role_locked
      ? []
      : ["remove_from_workspace"]
  return [
    ...superuserActionsFor(user, signedInId, scope),
    ...fromWorkspace,
    ...(withinReach(user, scope) ? installActionsFor(user, signedInId) : []),
  ]
}

export function useUsersScope(workspaceBase = base): UsersScope {
  const { principal } = useRouteContext({ from: "/_authed" })
  const slug = slugOf(workspaceBase)
  const multi =
    useQuery({
      ...instanceQuery(),
      select: (instance) => instance.workspace_mode === "multi",
    }).data === true
  const name = useQuery({
    ...myWorkspacesQuery(),
    enabled: multi && slug !== null,
    select: (mine) =>
      mine.workspaces.find((workspace) => workspace.slug === slug)?.name,
  }).data
  return {
    workspace: multi && slug !== null ? (name ?? "this workspace") : null,
    installActions: principal.manages_install === true,
    superuser: principal.install_superuser === true,
  }
}

export const lifecycleProblems: ProblemTexts = {
  codes: {
    not_deactivated:
      "Someone reactivated this user. Deactivate them before removing them.",
    role_locked:
      "This membership comes from a setting or a group, and the next sign-in would add it again.",
    last_admin: "At least one active Admin must remain in this workspace.",
    forbidden_role: "Only a Superuser can change a Superuser.",
    workspace_deleting: "This workspace is being deleted.",
  },
  notFound: "This user no longer exists.",
}

function runAction(id: string, action: UserAction): Promise<unknown> {
  const params = { params: { path: { id } } }
  switch (action) {
    case "remove_from_workspace":
      return api.DELETE("/users/{id}/membership", params).then(unwrap)
    case "deactivate":
      return installApi.POST("/users/{id}/deactivate", params).then(unwrap)
    case "reactivate":
      return installApi.POST("/users/{id}/reactivate", params).then(unwrap)
    case "remove":
      return installApi.DELETE("/users/{id}", params).then(unwrap)
    case "grant_superuser":
      return installApi.PUT("/install-superusers/{id}", params).then(unwrap)
    case "revoke_superuser":
      return installApi.DELETE("/install-superusers/{id}", params).then(unwrap)
  }
}

export function useUserAction() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: ({ id, action }: { id: string; action: UserAction }) =>
      runAction(id, action),
    onSettled: () =>
      Promise.all([
        queryClient.invalidateQueries({ queryKey: userKeys.list() }),
        queryClient.invalidateQueries({ queryKey: installKeys.all }),
      ]),
  })
}
