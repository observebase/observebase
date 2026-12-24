import { Outlet, createFileRoute, redirect } from "@tanstack/react-router"

import { markHomeChecked } from "@/home/home-dashboard"
import { getSession } from "@/lib/auth"
import { SkipLink } from "@/shell/skip-link"

function SignedInLayout() {
  return (
    <>
      <SkipLink />
      <Outlet />
    </>
  )
}

export const Route = createFileRoute("/_signedIn")({
  beforeLoad: async ({ location }) => {
    const session = await getSession()
    if (!session.authenticated) {
      throw redirect({
        to: "/login",
        search: { return_to: location.publicHref },
      })
    }
    markHomeChecked()
  },
  component: SignedInLayout,
})
