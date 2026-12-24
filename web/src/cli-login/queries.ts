import { useMutation, useQuery } from "@tanstack/react-query"

import { installApi } from "@/api/client"
import { unwrap } from "@/api/errors"
import { cliLoginKeys } from "@/api/keys"
import type { paths } from "@/api/schema.gen"

export type CLILoginRequest =
  paths["/auth/cli/requests/{id}"]["get"]["responses"][200]["content"]["application/json"]

export type CLIAnswer = "approve" | "deny"

export function useCLILoginRequest(id: string) {
  return useQuery({
    queryKey: cliLoginKeys.request(id),
    queryFn: ({ signal }) =>
      installApi
        .GET("/auth/cli/requests/{id}", { params: { path: { id } }, signal })
        .then(unwrap),
    gcTime: 0,
    staleTime: 0,
    refetchOnReconnect: false,
  })
}

export function useAnswerCLILogin(id: string) {
  return useMutation({
    gcTime: 0,
    mutationFn: async (answer: CLIAnswer) => {
      const params = { params: { path: { id } } }
      const result =
        answer === "approve"
          ? await installApi
              .POST("/auth/cli/requests/{id}/approve", params)
              .then(unwrap)
          : await installApi
              .POST("/auth/cli/requests/{id}/deny", params)
              .then(unwrap)
      return result.redirect_to
    },
  })
}
