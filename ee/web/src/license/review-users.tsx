import { Link } from "@tanstack/react-router"

export function ReviewUsers() {
  return (
    <Link
      to="/users"
      search={{ sort: "last_sign_in" }}
      className="underline underline-offset-3"
    >
      Review users by last sign-in
    </Link>
  )
}
