import type { User } from "./queries"

export function roleSourceHint(
  user: Pick<User, "role_source" | "role_group" | "role_set_by">
): string {
  switch (user.role_source) {
    case "admin_emails":
      return "Set in the server's settings"
    case "first_user":
      return "First user to sign in"
    case "group":
      return user.role_group === null
        ? "From an identity provider group"
        : `From the ${user.role_group} group`
    case "manual":
      return user.role_set_by === null
        ? "Set by an Admin"
        : `Set by ${user.role_set_by}`
    case "default":
      return "Default for new users"
  }
}
