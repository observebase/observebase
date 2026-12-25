import { Link, useRouteContext } from "@tanstack/react-router"
import { LogOutIcon } from "lucide-react"

import { everythingOffered } from "@/api/me"
import { Wordmark } from "@/components/brand/wordmark"
import { Button } from "@/components/ui/button"

import { visibleNavItems } from "./nav"
import { useSignOut } from "./use-sign-out"

export function AuditorBar() {
  const { principal } = useRouteContext({ from: "/_authed" })
  const { signOut, pending } = useSignOut()
  return (
    <header className="flex flex-none flex-wrap items-center gap-x-4 gap-y-1 border-b px-6 py-2 narrow:px-4">
      <Wordmark size={17} />
      <nav aria-label="Main" className="flex items-center gap-1">
        {visibleNavItems(principal.role, everythingOffered).map((item) => (
          <Link
            key={item.to}
            to={item.to}
            className="flex h-8 items-center rounded-control px-2.5 text-sm text-foreground no-underline outline-none hover:bg-nav-active focus-visible:ring-2 focus-visible:ring-ring aria-[current=page]:bg-nav-active"
          >
            {item.label}
          </Link>
        ))}
      </nav>
      <div className="ml-auto flex min-w-0 items-center gap-2">
        <span className="truncate text-13 text-muted-foreground">
          {principal.email || principal.name}
        </span>
        <Button
          size="sm"
          variant="outline"
          disabled={pending}
          onClick={() => void signOut()}
        >
          <LogOutIcon aria-hidden="true" />
          Sign out
        </Button>
      </div>
    </header>
  )
}
