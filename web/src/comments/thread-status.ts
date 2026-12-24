import { isActive } from "@/revisions/queries"

import type { Thread } from "./thread-queries"

export function threadStatusChange(
  thread: Pick<Thread, "allowed_actions" | "revision">
): "open" | "resolved" | null {
  if (thread.revision !== null && isActive(thread.revision.status)) return null
  if (thread.allowed_actions.includes("reopen")) return "open"
  if (thread.allowed_actions.includes("resolve")) return "resolved"
  return null
}
