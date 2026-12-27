import {
  Outlet,
  createFileRoute,
  redirect,
  useRouteContext,
} from "@tanstack/react-router"

import { useInboxLive } from "@/inbox/queries"
import { markHomeChecked } from "@/home/home-dashboard"
import { getSession } from "@/lib/auth"
import { ActivityStreamProvider } from "@/live/activity-stream"
import { agentInfoQuery } from "@/observebase/queries"
import { useRunsLive } from "@/observebase/use-runs-live"
import { auditorMayOpen } from "@/shell/nav"
import { OutsideWorkspace } from "@/shell/outside-workspace-error"
import { SkipLink } from "@/shell/skip-link"

function LiveReads() {
  useInboxLive()
  useRunsLive()
  return null
}

function AuthedLayout() {
  const { principal } = useRouteContext({ from: "/_authed" })
  if (principal.role === "auditor") {
    return (
      <>
        <SkipLink />
        <Outlet />
      </>
    )
  }
  return (
    <ActivityStreamProvider>
      <LiveReads />
      <SkipLink />
      <Outlet />
    </ActivityStreamProvider>
  )
}

export const Route = createFileRoute("/_authed")({
  beforeLoad: async ({ context, location }) => {
    const session = await getSession()
    if (!session.authenticated) {
      throw redirect({
        to: "/login",
        search: { return_to: location.publicHref },
      })
    }
    if (session.principal === null) throw new OutsideWorkspace()
    if (session.principal.role === "auditor") {
      if (!auditorMayOpen(location.pathname)) {
        throw redirect({ to: "/audit", replace: true })
      }
      return { principal: session.principal }
    }
    if (location.pathname !== "/") markHomeChecked()
    void context.queryClient.query(agentInfoQuery()).catch(() => undefined)
    return { principal: session.principal }
  },
  component: AuthedLayout,
})
