import type { HeldRole } from "@/lib/roles"

import type { ServiceAccount } from "./queries"

export type AccountChanges = {
  role?: HeldRole
  takes_runs?: boolean
  takes_a2a_tasks?: boolean
}

export function accountChanges(
  account: Pick<ServiceAccount, "role" | "takes_runs" | "takes_a2a_tasks">,
  wanted: { role: HeldRole; takesRuns: boolean; takesA2ATasks: boolean }
): AccountChanges | null {
  const changes: AccountChanges = {}
  if (wanted.role !== account.role) changes.role = wanted.role
  if (wanted.takesRuns !== account.takes_runs) {
    changes.takes_runs = wanted.takesRuns
  }
  if (wanted.takesA2ATasks !== account.takes_a2a_tasks) {
    changes.takes_a2a_tasks = wanted.takesA2ATasks
  }
  return Object.keys(changes).length === 0 ? null : changes
}
