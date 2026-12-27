import type { ServerOffers } from "@/api/me"
import { auditDatasourceUid } from "@/audit/audit-source"
import { logsPath } from "@/lib/links"
import { roleAtLeast, type PrincipalRole, type Role } from "@/lib/roles"
import { countText } from "@/lib/text"

export type NavPath =
  | "/"
  | "/observations"
  | "/alerts"
  | "/dashboards"
  | "/knowledge"
  | "/logs"
  | "/traces"
  | "/explore/metrics"
  | "/services"
  | "/agents"
  | "/action-requests"
  | "/datasources"
  | "/keys"
  | "/users"
  | "/audit"
  | "/trash"
  | "/settings"

export type NavGroup = "home" | "respond" | "explore" | "agents" | "manage"

export type NavItem = {
  to: NavPath
  label: string
  group: NavGroup
  minRole: Role
}

export const mainGroups: readonly {
  id: Exclude<NavGroup, "manage">
  label: string | null
}[] = [
  { id: "home", label: null },
  { id: "respond", label: "Respond" },
  { id: "explore", label: "Explore" },
  { id: "agents", label: "Agents" },
]

const navItems: readonly NavItem[] = [
  { to: "/", label: "Home", group: "home", minRole: "viewer" },
  { to: "/alerts", label: "Alerts", group: "respond", minRole: "viewer" },
  {
    to: "/observations",
    label: "Observations",
    group: "respond",
    minRole: "viewer",
  },
  {
    to: "/action-requests",
    label: "Action requests",
    group: "respond",
    minRole: "editor",
  },
  { to: "/services", label: "Services", group: "explore", minRole: "viewer" },
  {
    to: "/dashboards",
    label: "Dashboards",
    group: "explore",
    minRole: "viewer",
  },
  {
    to: "/explore/metrics",
    label: "Metrics",
    group: "explore",
    minRole: "viewer",
  },
  { to: "/logs", label: "Logs", group: "explore", minRole: "viewer" },
  { to: "/traces", label: "Traces", group: "explore", minRole: "viewer" },
  { to: "/agents", label: "Agent Studio", group: "agents", minRole: "viewer" },
  {
    to: "/knowledge",
    label: "Knowledge Base",
    group: "agents",
    minRole: "viewer",
  },
  {
    to: "/datasources",
    label: "Datasources",
    group: "manage",
    minRole: "admin",
  },
  { to: "/keys", label: "API keys", group: "manage", minRole: "admin" },
  { to: "/users", label: "Users", group: "manage", minRole: "admin" },
  { to: "/audit", label: "Audit", group: "manage", minRole: "admin" },
  { to: "/trash", label: "Trash", group: "manage", minRole: "viewer" },
  { to: "/settings", label: "Settings", group: "manage", minRole: "viewer" },
]

export type PageOffers = Pick<ServerOffers, "studio" | "mcp_sources">

export function auditorMayOpen(pathname: string): boolean {
  return pathname === "/audit" || pathname === "/settings"
}

export function visibleNavItems(
  role: PrincipalRole,
  offers: PageOffers
): NavItem[] {
  if (role === "auditor") {
    return navItems.filter((item) => auditorMayOpen(item.to))
  }
  return navItems.filter(
    (item) =>
      roleAtLeast(role, item.minRole) &&
      (offers.studio || item.to !== "/agents") &&
      (offers.mcp_sources || item.to !== "/action-requests")
  )
}

export function isNavItemActive(to: NavPath, pathname: string): boolean {
  if (pathname === logsPath(auditDatasourceUid)) return to === "/audit"
  if (to === "/") {
    return (
      pathname === "/" ||
      pathname === "/chats" ||
      pathname.startsWith("/chats/")
    )
  }
  if (to === "/traces" && pathname.startsWith("/t/")) return true
  if (to === "/observations" && pathname.startsWith("/o/")) return true
  if (to === "/dashboards" && pathname === "/import") return true
  return pathname === to || pathname.startsWith(`${to}/`)
}

export type SubNavRow = {
  id: string
  paths: readonly string[]
}

export type ParentState = "current" | "contains-current" | "none"

export function subNavState(
  item: NavItem,
  rows: readonly SubNavRow[],
  pathname: string
): { parent: ParentState; currentId: string | null } {
  const current = rows.find((row) => row.paths.includes(pathname))
  if (current !== undefined) {
    return { parent: "contains-current", currentId: current.id }
  }
  return {
    parent: isNavItemActive(item.to, pathname) ? "current" : "none",
    currentId: null,
  }
}

export const unreadLabelCap = 99

export function unreadBadge(count: number | null): string | null {
  if (count === null || count <= 0) return null
  return countText(count, { cap: unreadLabelCap })
}

export function countLabel(shown: number, more: boolean): string | null {
  if (shown <= 0) return null
  return more ? `${shown}+` : String(shown)
}
