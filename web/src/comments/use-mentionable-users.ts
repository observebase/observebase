import { useQuery } from "@tanstack/react-query"

import { api } from "@/api/client"
import { unwrap } from "@/api/errors"
import { threadKeys } from "@/api/keys"

import type { MentionUser } from "./mentions"

export type MentionableUsers = {
  users: MentionUser[]
  searching: boolean
}

export function useMentionableUsers(
  target: string | null,
  term: string,
  enabled: boolean
): MentionableUsers {
  const query = useQuery({
    queryKey: [...threadKeys.all, "mentionable", target, term] as const,
    queryFn: ({ signal }) =>
      api
        .GET("/threads/mentionable", {
          params: { query: { target: target ?? "", q: term } },
          signal,
        })
        .then(unwrap),
    enabled: enabled && target !== null,
    staleTime: 30_000,
    placeholderData: (previous) => previous,
  })
  return {
    users: query.data?.users ?? [],
    searching: query.isFetching,
  }
}
