import {
  queryOptions,
  useMutation,
  useQueryClient,
} from "@tanstack/react-query"

import { installApi } from "@/api/client"
import { unwrap } from "@/api/errors"
import { installKeys } from "@/api/keys"
import type { components } from "@/api/schema.gen"

export type License = components["schemas"]["License"]
export type LicenseStatus = components["schemas"]["LicenseStatus"]

const refreshMs = 10 * 60 * 1000

export function licenseQuery() {
  return queryOptions({
    queryKey: installKeys.license(),
    queryFn: ({ signal }) =>
      installApi.GET("/license", { signal }).then(unwrap),
    refetchInterval: refreshMs,
  })
}

export function licenseUsageQuery() {
  return queryOptions({
    queryKey: installKeys.licenseUsage(),
    queryFn: ({ signal }) =>
      installApi.GET("/license/usage", { signal }).then(unwrap),
  })
}

export function useLoadLicense() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: async (chosen: File) =>
      installApi
        .POST("/license", { body: { file: await chosen.text() } })
        .then(unwrap),
    onSuccess: (status) =>
      queryClient.setQueryData(licenseQuery().queryKey, status),
  })
}
