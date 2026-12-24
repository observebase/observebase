import { roleSourceHint } from "./role-source"
import type { User } from "./queries"

export function RoleSourceLine({
  user,
}: {
  user: Pick<User, "role_source" | "role_group" | "role_set_by">
}) {
  const hint = roleSourceHint(user)
  return (
    <span
      className="block max-w-full truncate text-xs text-muted-foreground"
      title={
        user.role_source === "admin_emails"
          ? "Listed in OBSERVEBASE_ADMIN_EMAILS on the server"
          : hint
      }
    >
      {hint}
    </span>
  )
}
