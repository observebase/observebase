import type { ReactNode } from "react"
import { Link, useRouteContext } from "@tanstack/react-router"

import { EmptyState } from "@/components/empty-state"
import { buttonVariants } from "@/components/ui/button"
import { roleAtLeast } from "@/lib/roles"
import { cn } from "@/lib/utils"

export function NoDatasource({
  title,
  framed = false,
  children,
}: {
  title: string
  framed?: boolean
  children?: ReactNode
}) {
  const { principal } = useRouteContext({ from: "/_authed" })
  const admin = roleAtLeast(principal.role, "admin")
  return (
    <EmptyState
      framed={framed}
      title={title}
      docs="connect/datasources-in-the-app"
      action={
        admin ? (
          <Link
            to="/datasources"
            className={cn(buttonVariants({ variant: "outline" }))}
          >
            Add a datasource
          </Link>
        ) : null
      }
    >
      {admin ? children : <>{children} Only an Admin can add one.</>}
    </EmptyState>
  )
}
