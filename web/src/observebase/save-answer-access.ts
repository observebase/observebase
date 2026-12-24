import type { PrincipalRole } from "@/lib/roles"

import type { ObservebaseRequest } from "./queries"

export function maySaveAnswer(
  request: Pick<
    ObservebaseRequest,
    "requested_by" | "dashboard_id" | "read_only"
  >,
  viewer: { id: string; role: PrincipalRole }
): boolean {
  if (request.requested_by.id === viewer.id) return !request.read_only
  return viewer.role === "superuser" && request.dashboard_id !== null
}
