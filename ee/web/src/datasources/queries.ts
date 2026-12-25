import { queryOptions } from "@tanstack/react-query"

import { api } from "@/api/client"
import { ApiError, unwrap } from "@/api/errors"
import { datasourceKeys } from "@/api/keys"

export function userGroupsQuery(uid: string) {
  return queryOptions({
    queryKey: datasourceKeys.userGroups(uid),
    queryFn: ({ signal }) =>
      api
        .GET("/datasources/{uid}/user-groups", {
          params: { path: { uid } },
          signal,
        })
        .then(unwrap)
        .then((answer) => answer.user_groups.map((group) => group.id))
        .catch((error: unknown) => {
          if (error instanceof ApiError && error.status === 404) return null
          throw error
        }),
  })
}

export function saveUserGroups(uid: string, ids: readonly string[]) {
  return api
    .PUT("/datasources/{uid}/user-groups", {
      params: { path: { uid } },
      body: { user_group_ids: [...ids] },
    })
    .then(unwrap)
}
