import { queryOptions } from "@tanstack/react-query"

import { installApi } from "@/api/client"
import { unwrap } from "@/api/errors"
import { myWorkspaceKeys } from "@/api/keys"
import type { components } from "@/api/schema.gen"

export type MemberWorkspace = components["schemas"]["MemberWorkspace"]

export function myWorkspacesQuery() {
  return queryOptions({
    queryKey: myWorkspaceKeys.list(),
    queryFn: ({ signal }) =>
      installApi.GET("/me/workspaces", { signal }).then(unwrap),
  })
}

export function workspaceHome(slug: string): string {
  return `/w/${slug}/`
}
