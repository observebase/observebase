import {
  queryOptions,
  useMutation,
  useQueryClient,
} from "@tanstack/react-query"

import { api } from "@/api/client"
import { type ProblemTexts, unwrap } from "@/api/errors"
import { teamKeys } from "@/api/keys"
import type { components } from "@/api/schema.gen"
import { followCursor } from "@/lib/follow-cursor"

import type { User } from "./queries"

export type Team = components["schemas"]["Team"]

const maxTeamNameLength = 100
const everyPageSize = 250
const everyPageLimit = 100

export function teamsQuery() {
  return queryOptions({
    queryKey: teamKeys.list(),
    queryFn: ({ signal }) =>
      followCursor(
        (cursor) =>
          api
            .GET("/teams", {
              params: {
                query: {
                  limit: everyPageSize,
                  ...(cursor === undefined ? {} : { cursor }),
                },
              },
              signal,
            })
            .then(unwrap)
            .then((page) => ({ items: page.teams, next: page.next_cursor })),
        everyPageLimit
      ),
    staleTime: 30_000,
  })
}

export function teamsPageQuery(page: number, pageSize: number) {
  return queryOptions({
    queryKey: teamKeys.page(page, pageSize),
    queryFn: ({ signal }) =>
      api
        .GET("/teams", {
          params: { query: { limit: pageSize, offset: (page - 1) * pageSize } },
          signal,
        })
        .then(unwrap),
    placeholderData: (previous) => previous,
    staleTime: 30_000,
  })
}

export function teamNameProblem(name: string): string | null {
  const trimmed = name.trim()
  if (trimmed === "") return "Enter a name."
  if (Array.from(trimmed).length > maxTeamNameLength) {
    return "User group names are at most 100 characters."
  }
  return null
}

export const teamProblems: ProblemTexts = {
  codes: {
    team_exists: "A user group with this name already exists.",
    too_many_teams: "200 user groups already exist. Delete one first.",
  },
  notFound: "This user group or user no longer exists.",
}

export function candidatesFor(team: Team, users: readonly User[]): User[] {
  const members = new Set(team.members.map((member) => member.id))
  return users.filter(
    (user) => user.deactivated_at === null && !members.has(user.id)
  )
}

function useTeamMutation<T, R>(run: (input: T) => Promise<R>) {
  const queryClient = useQueryClient()
  return useMutation({
    mutationFn: run,
    onSettled: () => queryClient.invalidateQueries({ queryKey: teamKeys.all }),
  })
}

export function useCreateTeam() {
  return useTeamMutation((name: string) =>
    api.POST("/teams", { body: { name: name.trim() } }).then(unwrap)
  )
}

export function useRenameTeam() {
  return useTeamMutation(({ id, name }: { id: string; name: string }) =>
    api
      .PATCH("/teams/{id}", {
        params: { path: { id } },
        body: { name: name.trim() },
      })
      .then(unwrap)
  )
}

export function useDeleteTeam() {
  return useTeamMutation((id: string) =>
    api.DELETE("/teams/{id}", { params: { path: { id } } }).then(unwrap)
  )
}

export function useTeamMember() {
  return useTeamMutation(
    ({ team, user, add }: { team: string; user: string; add: boolean }) => {
      const params = { params: { path: { id: team, user_id: user } } }
      return (
        add
          ? api.PUT("/teams/{id}/members/{user_id}", params)
          : api.DELETE("/teams/{id}/members/{user_id}", params)
      ).then(unwrap)
    }
  )
}
