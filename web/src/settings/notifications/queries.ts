import {
  queryOptions,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query"

import { api } from "@/api/client"
import { unwrap } from "@/api/errors"
import { mailServerKeys, notificationKeys } from "@/api/keys"
import type { components } from "@/api/schema.gen"

export type MailServer = components["schemas"]["MailServer"]
export type MailServerBody = components["schemas"]["SetMailServerRequest"]
export type Notification = components["schemas"]["Notification"]

const waitingPollMs = 3_000
const idlePollMs = 30_000

export function mailServerQuery() {
  return queryOptions({
    queryKey: mailServerKeys.all,
    queryFn: ({ signal }) => api.GET("/mail-server", { signal }).then(unwrap),
  })
}

export function useSetMailServer() {
  const queryClient = useQueryClient()
  return useMutation({
    gcTime: 0,
    mutationFn: (body: MailServerBody) =>
      api.PUT("/mail-server", { body }).then(unwrap),
    onSettled: () =>
      queryClient.invalidateQueries({ queryKey: mailServerKeys.all }),
  })
}

export function useRemoveMailServer() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: () => api.DELETE("/mail-server").then(unwrap),
    onSettled: () =>
      queryClient.invalidateQueries({ queryKey: mailServerKeys.all }),
  })
}

export function useNotificationsPage(page: number, pageSize: number) {
  return useQuery({
    queryKey: notificationKeys.page(page, pageSize),
    queryFn: ({ signal }) =>
      api
        .GET("/notifications", {
          params: { query: { limit: pageSize, offset: (page - 1) * pageSize } },
          signal,
        })
        .then(unwrap),
    placeholderData: (previous) => previous,
    refetchInterval: (query) =>
      query.state.data?.notifications.some((n) => n.state === "waiting")
        ? waitingPollMs
        : idlePollMs,
  })
}

export function useTestNotification() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (userId: string) =>
      api
        .POST("/notifications/test", { body: { user_id: userId } })
        .then(unwrap),
    onSettled: () =>
      queryClient.invalidateQueries({ queryKey: notificationKeys.all }),
  })
}
