import { Link } from "@tanstack/react-router"

export function AlertService({ name }: { name: string }) {
  return (
    <Link
      to="/services"
      search={{ q: name }}
      className="wrap-anywhere underline underline-offset-4"
    >
      {name}
    </Link>
  )
}
