import {
  queryOptions,
  useMutation,
  useQueryClient,
} from "@tanstack/react-query"
import { toast } from "sonner"

import { api } from "@/api/client"
import { ApiError, problemText, unwrap } from "@/api/errors"
import { signInKeys } from "@/api/keys"
import type { components } from "@/api/schema.gen"

export type BrowserSignIn = components["schemas"]["BrowserSession"]
export type CommandLineSignIn = components["schemas"]["CLISession"]

export function browsersQuery() {
  return queryOptions({
    queryKey: signInKeys.browsers(),
    queryFn: ({ signal }) => api.GET("/me/sessions", { signal }).then(unwrap),
  })
}

export function commandLinesQuery() {
  return queryOptions({
    queryKey: signInKeys.commandLines(),
    queryFn: ({ signal }) =>
      api.GET("/me/cli-sessions", { signal }).then(unwrap),
  })
}

function hasEnded(error: unknown): boolean {
  return error instanceof ApiError && error.status === 404
}

function useSignOut<T>(end: (target: T) => Promise<unknown>) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (target: T) =>
      end(target).catch((error: unknown) => {
        if (!hasEnded(error)) throw error
      }),
    onSuccess: () => toast.success("Signed out"),
    onError: (error) =>
      toast.error(problemText(error, { fallback: "Could not sign out" })),
    onSettled: () =>
      queryClient.invalidateQueries({ queryKey: signInKeys.all }),
  })
}

export function useSignOutBrowser() {
  return useSignOut((id: string) =>
    api.DELETE("/me/sessions/{id}", { params: { path: { id } } }).then(unwrap)
  )
}

export function useSignOutOtherBrowsers() {
  return useSignOut<undefined>(() => api.DELETE("/me/sessions").then(unwrap))
}

export function useSignOutCommandLine() {
  return useSignOut((id: string) =>
    api
      .DELETE("/me/cli-sessions/{id}", { params: { path: { id } } })
      .then(unwrap)
  )
}
