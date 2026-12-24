import {
  queryOptions,
  type QueryClient,
  useMutation,
  useQueryClient,
} from "@tanstack/react-query"

import { api } from "@/api/client"
import { ApiError, problemText, unwrap } from "@/api/errors"
import { agentKeys, serviceAccountKeys } from "@/api/keys"
import type { paths } from "@/api/schema.gen"
import { followCursor } from "@/lib/follow-cursor"
import type { HeldRole } from "@/lib/roles"

import type { AccountChanges } from "./account-changes"

export type ServiceAccount =
  paths["/service-accounts"]["post"]["responses"][201]["content"]["application/json"]

export type ServiceAccountKey =
  paths["/service-accounts/{id}/keys"]["get"]["responses"][200]["content"]["application/json"]["items"][number]

const everyPageSize = 250
const everyPageLimit = 100

export function serviceAccountsQuery() {
  return queryOptions({
    queryKey: serviceAccountKeys.list(),
    queryFn: ({ signal }) =>
      followCursor(
        (cursor) =>
          api
            .GET("/service-accounts", {
              params: {
                query: {
                  limit: everyPageSize,
                  ...(cursor === undefined ? {} : { cursor }),
                },
              },
              signal,
            })
            .then(unwrap)
            .then((page) => ({ items: page.items, next: page.next_cursor })),
        everyPageLimit
      ),
  })
}

export function serviceAccountsPageQuery(page: number, pageSize: number) {
  return queryOptions({
    queryKey: serviceAccountKeys.page(page, pageSize),
    queryFn: ({ signal }) =>
      api
        .GET("/service-accounts", {
          params: { query: { limit: pageSize, offset: (page - 1) * pageSize } },
          signal,
        })
        .then(unwrap),
    placeholderData: (previous) => previous,
  })
}

export function serviceAccountKeysQuery(accountId: string) {
  return queryOptions({
    queryKey: serviceAccountKeys.keys(accountId),
    queryFn: ({ signal }) =>
      followCursor(
        (cursor) =>
          api
            .GET("/service-accounts/{id}/keys", {
              params: {
                path: { id: accountId },
                query: {
                  limit: everyPageSize,
                  ...(cursor === undefined ? {} : { cursor }),
                },
              },
              signal,
            })
            .then(unwrap)
            .then((page) => ({ items: page.items, next: page.next_cursor })),
        everyPageLimit
      ),
    staleTime: 0,
    refetchOnWindowFocus: true,
  })
}

function invalidateAccounts(queryClient: QueryClient) {
  return Promise.all([
    queryClient.invalidateQueries({ queryKey: serviceAccountKeys.list() }),
    queryClient.invalidateQueries({ queryKey: serviceAccountKeys.pages() }),
  ])
}

export function useCreateServiceAccount() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (input: {
      name: string
      description?: string
      role: HeldRole
    }) => api.POST("/service-accounts", { body: input }).then(unwrap),
    onSuccess: () => invalidateAccounts(queryClient),
  })
}

export function useUpdateServiceAccount() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: ({ id, ...changes }: { id: string } & AccountChanges) =>
      api
        .PATCH("/service-accounts/{id}", {
          params: { path: { id } },
          body: changes,
        })
        .then(unwrap),
    onSuccess: () =>
      Promise.all([
        invalidateAccounts(queryClient),
        queryClient.invalidateQueries({ queryKey: agentKeys.all }),
      ]),
  })
}

export function useCreateKey() {
  const queryClient = useQueryClient()
  return useMutation({
    gcTime: 0,
    mutationFn: ({
      accountId,
      name,
      expires_at,
    }: {
      accountId: string
      name: string
      expires_at: string | null
    }) =>
      api
        .POST("/service-accounts/{id}/keys", {
          params: { path: { id: accountId } },
          body: { name, expires_at },
        })
        .then(unwrap),
    onSuccess: (_response, { accountId }) =>
      queryClient.invalidateQueries({
        queryKey: serviceAccountKeys.keys(accountId),
      }),
  })
}

export function useRevokeKey(accountId: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (keyId: string) =>
      api
        .DELETE("/service-accounts/{id}/keys/{key_id}", {
          params: { path: { id: accountId, key_id: keyId } },
        })
        .then(unwrap),
    onSettled: () => {
      void queryClient.invalidateQueries({
        queryKey: serviceAccountKeys.keys(accountId),
      })
    },
  })
}

export function useRenameKey(accountId: string) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: ({ keyId, name }: { keyId: string; name: string }) =>
      api
        .PATCH("/service-accounts/{id}/keys/{key_id}", {
          params: { path: { id: accountId, key_id: keyId } },
          body: { name },
        })
        .then(unwrap),
    onSettled: () =>
      queryClient.invalidateQueries({
        queryKey: serviceAccountKeys.keys(accountId),
      }),
  })
}

export function accountProblemText(
  error: unknown,
  subject: { accountName?: string; what: "account" | "key" | "revoke" }
): string {
  if (error instanceof ApiError) {
    if (error.status === 409 && error.code === "conflict") {
      return `A service account named ${subject.accountName} already exists.`
    }
    if (error.status === 403) {
      return "Your account cannot manage service accounts."
    }
  }
  return problemText(error, {
    notFound:
      subject.what === "revoke"
        ? "This key no longer exists."
        : "This service account no longer exists.",
  })
}
