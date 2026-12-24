import type { components } from "@/api/schema.gen"

export type Role = components["schemas"]["Role"]

export type HeldRole = components["schemas"]["HeldRole"]

export type MemberRole = components["schemas"]["MemberRole"]

export type PrincipalRole = components["schemas"]["PrincipalRole"]

export const roles: readonly Role[] = ["admin", "editor", "commenter", "viewer"]

export const heldRoles: readonly HeldRole[] = ["superuser", ...roles]

export const memberRoles: readonly MemberRole[] = [...roles, "auditor"]

export function roleAtLeast(role: PrincipalRole, min: HeldRole): boolean {
  return role !== "auditor" && heldRoles.indexOf(role) <= heldRoles.indexOf(min)
}

export function readsAudit(role: PrincipalRole): boolean {
  return role === "auditor" || roleAtLeast(role, "admin")
}

export const roleLabels: Record<PrincipalRole, string> = {
  superuser: "Superuser",
  admin: "Admin",
  editor: "Editor",
  commenter: "Commenter",
  viewer: "Viewer",
  auditor: "Auditor",
}
