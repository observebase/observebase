import type { PrincipalRole } from "@/lib/roles"

import type { ServiceAccount } from "./queries"

export function managedBySuperusers(
  account: Pick<ServiceAccount, "role">,
  viewerRole: PrincipalRole
): boolean {
  return account.role === "superuser" && viewerRole !== "superuser"
}
