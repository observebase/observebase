import { useMutation, useQuery } from "@tanstack/react-query"

import { apiFor, installApi } from "@/api/client"
import { unwrap } from "@/api/errors"
import { connectKeys } from "@/api/keys"
import type { paths } from "@/api/schema.gen"

export type ConnectionRequest =
  paths["/oauth/requests/{id}"]["get"]["responses"][200]["content"]["application/json"]

export type MemberWorkspace =
  paths["/me/workspaces"]["get"]["responses"][200]["content"]["application/json"]["workspaces"][number]

export type Answer = "approve" | "deny"

function workspaceBaseOf(slug: string | null): string {
  return slug === null ? "" : `/w/${slug}`
}

export function useConnectionRequest(id: string, slug: string | null = null) {
  return useQuery({
    queryKey: connectKeys.request(id, slug),
    queryFn: ({ signal }) =>
      apiFor(workspaceBaseOf(slug))
        .GET("/oauth/requests/{id}", { params: { path: { id } }, signal })
        .then(unwrap),
    gcTime: 0,
    staleTime: 0,
    refetchOnReconnect: false,
  })
}

export function useWorkspaceMode() {
  return useQuery({
    queryKey: connectKeys.mode(),
    queryFn: ({ signal }) =>
      installApi
        .GET("/instance", { signal })
        .then(unwrap)
        .then((instance) => instance.workspace_mode),
    staleTime: Infinity,
  })
}

export function useMyWorkspaces(enabled: boolean) {
  return useQuery({
    queryKey: connectKeys.workspaces(),
    queryFn: ({ signal }) =>
      installApi
        .GET("/me/workspaces", { signal })
        .then(unwrap)
        .then((list) => list.workspaces),
    enabled,
  })
}

export function useAnswerConnection(id: string) {
  return useMutation({
    gcTime: 0,
    mutationFn: async ({
      answer,
      slug,
    }: {
      answer: Answer
      slug: string | null
    }) => {
      const params = { params: { path: { id } } }
      const result =
        answer === "approve"
          ? await apiFor(workspaceBaseOf(slug))
              .POST("/oauth/requests/{id}/approve", params)
              .then(unwrap)
          : await installApi
              .POST("/oauth/requests/{id}/deny", params)
              .then(unwrap)
      return result.redirect_to
    },
  })
}
