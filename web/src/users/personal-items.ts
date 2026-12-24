import type { User } from "./queries"

function counted(count: number, one: string, many: string): string | null {
  if (count === 0) return null
  return `${count.toLocaleString("en-US")} ${count === 1 ? one : many}`
}

function listed(parts: readonly string[]): string {
  const last = parts.at(-1) ?? ""
  return parts.length < 2
    ? last
    : `${parts.slice(0, -1).join(", ")} and ${last}`
}

export function deletedWithUser(items: User["personal_items"]): string | null {
  const held = [
    counted(items?.dashboards ?? 0, "dashboard", "dashboards"),
    counted(items?.observations ?? 0, "observation", "observations"),
    counted(items?.saved_searches ?? 0, "saved search", "saved searches"),
  ].filter((part) => part !== null)
  return held.length === 0
    ? null
    : `Also deletes ${listed(held)} in their My Dashboards.`
}
