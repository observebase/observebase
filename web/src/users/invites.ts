import {
  queryOptions,
  useMutation,
  useQueryClient,
} from "@tanstack/react-query"

import { api } from "@/api/client"
import { type ProblemTexts, unwrap } from "@/api/errors"
import { userKeys } from "@/api/keys"
import { unannouncedPollMs } from "@/api/poll"
import type { components } from "@/api/schema.gen"
import { pageOffset, type PageSize } from "@/lib/paging"
import type { Role } from "@/lib/roles"

export type Invite = components["schemas"]["Invite"]

const maxEmailBytes = 254

export function invitesPageQuery(page: number, pageSize: PageSize) {
  return queryOptions({
    queryKey: userKeys.invitesPage(page, pageSize),
    queryFn: ({ signal }) =>
      api
        .GET("/invites", {
          params: {
            query: { limit: pageSize, offset: pageOffset(page, pageSize) },
          },
          signal,
        })
        .then(unwrap),
    staleTime: 30_000,
    refetchInterval: unannouncedPollMs,
    placeholderData: (previous) => previous,
  })
}

export function inviteEmailProblem(email: string): string | null {
  const trimmed = email.trim()
  if (trimmed === "") return "Enter an email address."
  const at = trimmed.lastIndexOf("@")
  if (/\s/.test(trimmed) || at < 1 || at === trimmed.length - 1) {
    return "Enter one email address, like name@example.com."
  }
  if (new TextEncoder().encode(trimmed).length > maxEmailBytes) {
    return "Email addresses are at most 254 characters."
  }
  return null
}

export const inviteProblems: ProblemTexts = {
  codes: {
    already_member:
      "Someone with this email has already signed in. Change their role in the Users table instead.",
    email_domain_not_allowed:
      "Users with this email cannot sign in. Add its domain to the allowed email domains in the sign-in settings first.",
  },
  notFound:
    "This invite no longer exists. It was withdrawn, or the user has signed in.",
}

export function useSaveInvite() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: ({ email, role }: { email: string; role: Role }) =>
      api
        .POST("/invites", { body: { email: email.trim(), role } })
        .then(unwrap),
    onSettled: () =>
      queryClient.invalidateQueries({ queryKey: userKeys.invites() }),
  })
}

export function useWithdrawInvite() {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: (id: string) =>
      api.DELETE("/invites/{id}", { params: { path: { id } } }).then(unwrap),
    onSettled: () =>
      queryClient.invalidateQueries({ queryKey: userKeys.invites() }),
  })
}
