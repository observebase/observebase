import { AuthorMark } from "@/components/author-mark"
import {
  a2aAgentMark,
  clientMark,
  keyAgentMark,
  observebaseAgentMark,
  userTint,
  customAgentMark,
} from "@/lib/author"

import type { AgentListItem, ServiceAccountRow } from "./queries"
import { presenceLabel, type Presence } from "./stats"

export function PresenceStatus({
  presence,
  lastSeenAt,
}: {
  presence: Presence
  lastSeenAt: string | null
}) {
  return (
    <span className="inline-flex items-center gap-1.5">
      {presence !== "offline" ? (
        <span
          aria-hidden="true"
          className="size-1.5 flex-none rounded-full bg-status-ok"
        />
      ) : null}
      {presenceLabel(presence, lastSeenAt)}
    </span>
  )
}

export function grantMark(clientName: string, userId: string | null) {
  return clientMark(clientName, userId === null ? null : userTint(userId))
}

export function accountMark(row: Pick<ServiceAccountRow, "name">) {
  return keyAgentMark(row.name)
}

function rowMark(row: AgentListItem) {
  switch (row.kind) {
    case "builtin":
      return observebaseAgentMark
    case "custom":
      return customAgentMark(row.name)
    case "mcp":
      return grantMark(row.name, row.owner?.id ?? null)
    case "service_account":
      return keyAgentMark(row.name)
    case "a2a":
      return a2aAgentMark(row.name)
  }
}

export function AgentRowMark({ row }: { row: AgentListItem }) {
  return <AuthorMark mark={rowMark(row)} />
}
