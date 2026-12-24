import { useQuery } from "@tanstack/react-query"

import { instanceQuery } from "@/api/instance"
import { base, slugOf } from "@/lib/workspace-base"

import { myWorkspacesQuery, type MemberWorkspace } from "./queries"

type Workspaces = {
  isPending: boolean
  multi: boolean
  current: MemberWorkspace | undefined
  all: readonly MemberWorkspace[]
}

export function useWorkspaces(workspaceBase = base): Workspaces {
  const mode = useQuery({
    ...instanceQuery(),
    select: (instance) => instance.workspace_mode,
  })
  const mine = useQuery(myWorkspacesQuery())
  const multi = mode.data === "multi"
  const all =
    mode.data === undefined || mine.data === undefined
      ? []
      : mine.data.workspaces
  const slug = slugOf(workspaceBase)
  return {
    isPending: mode.isPending || mine.isPending,
    multi,
    current: multi ? all.find((workspace) => workspace.slug === slug) : all[0],
    all,
  }
}
