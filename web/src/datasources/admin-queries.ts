import * as z from "zod/mini"
import {
  queryOptions,
  useMutation,
  useQueryClient,
} from "@tanstack/react-query"

import { api } from "@/api/client"
import { ApiError, toApiError, unwrap } from "@/api/errors"
import { datasourceKeys } from "@/api/keys"
import type { components } from "@/api/schema.gen"
import { edition } from "@/edition"
import { validItems } from "@/lib/parse"

import type { DatasourceDraft } from "./draft"

type FieldProblem = { field: string; message: string }

export type DatasourceUser =
  components["schemas"]["DatasourceInUseError"]["used_by"][number]

export type HeldItem = NonNullable<
  components["schemas"]["RestrictedContentError"]["items"]
>[number]

export class DatasourceError extends ApiError {
  readonly fields: FieldProblem[]
  readonly usedBy: DatasourceUser[]
  readonly held: HeldItem[]
  readonly unlisted: number
  readonly hidden: number

  constructor(base: ApiError, body: unknown) {
    super(base.status, base.code, base.message)
    const read = z.parse(errorBody, body)
    this.fields = read.fields
    this.usedBy = read.used_by
    this.held = read.items
    this.unlisted = read.unlisted
    this.hidden = read.hidden
  }
}

const fieldProblem = z.object({ field: z.string(), message: z.string() })

const datasourceUser = z.object({
  kind: z.enum(["dashboard", "saved_search"]),
  id: z.string(),
  title: z.string(),
})

const heldItem = z.object({
  kind: z.enum(["dashboard", "observation", "saved_search", "proposal"]),
  id: z.string(),
  title: z.string(),
  folder_id: z.string(),
  folder_title: z.string(),
})

const count = z.catch(z.number(), 0)

const errorBody = z.catch(
  z.object({
    fields: z.catch(validItems<FieldProblem>(fieldProblem), []),
    used_by: z.catch(validItems<DatasourceUser>(datasourceUser), []),
    items: z.catch(validItems<HeldItem>(heldItem), []),
    unlisted: count,
    hidden: count,
  }),
  { fields: [], used_by: [], items: [], unlisted: 0, hidden: 0 }
)

function settle<T>(result: {
  data?: T
  error?: unknown
  response: Response
}): T {
  if (!result.response.ok || result.error !== undefined) {
    throw new DatasourceError(
      toApiError(result.response, result.error),
      result.error
    )
  }
  return unwrap(result)
}

export function datasourceConfigQuery(uid: string) {
  return queryOptions({
    queryKey: datasourceKeys.config(uid),
    queryFn: ({ signal }) =>
      api
        .GET("/datasources/{uid}/config", {
          params: { path: { uid } },
          signal,
        })
        .then(settle),
    gcTime: 0,
  })
}

export function useCreateDatasource() {
  const queryClient = useQueryClient()
  return useMutation({
    gcTime: 0,
    mutationFn: (draft: DatasourceDraft) =>
      api.POST("/datasources", { body: draft }).then(settle),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: datasourceKeys.all }),
  })
}

export function useUpdateDatasource(uid: string) {
  const queryClient = useQueryClient()
  return useMutation({
    gcTime: 0,
    mutationFn: async ({
      draft,
      userGroups,
    }: {
      draft: DatasourceDraft
      userGroups?: readonly string[] | undefined
    }) => {
      await api
        .PATCH("/datasources/{uid}", {
          params: { path: { uid } },
          body: draft,
        })
        .then(settle)
      if (userGroups !== undefined) {
        await edition.datasourceUserGroups?.save(uid, userGroups)
      }
    },
    onSettled: () =>
      queryClient.invalidateQueries({ queryKey: datasourceKeys.all }),
  })
}

export function useDeleteDatasource() {
  const queryClient = useQueryClient()
  return useMutation({
    gcTime: 0,
    mutationFn: (uid: string) =>
      api
        .DELETE("/datasources/{uid}", { params: { path: { uid } } })
        .then(settle),
    onSuccess: () =>
      queryClient.invalidateQueries({ queryKey: datasourceKeys.all }),
  })
}

export function useTestDatasource() {
  return useMutation({
    gcTime: 0,
    mutationFn: ({
      draft,
      base,
    }: {
      draft: DatasourceDraft
      base?: string | undefined
    }) =>
      api
        .POST("/datasources/test", {
          params: { query: base === undefined ? {} : { base } },
          body: draft,
        })
        .then(settle),
  })
}

export type DatasourceAccessRequest =
  components["schemas"]["DatasourceAccessRequest"]

export function accessRequestsQuery(uid: string) {
  return queryOptions({
    queryKey: datasourceKeys.accessRequests(uid),
    queryFn: ({ signal }) =>
      api
        .GET("/datasources/{uid}/access-requests", {
          params: { path: { uid } },
          signal,
        })
        .then(unwrap),
    select: (data) => data.items,
  })
}
