import { createFileRoute, redirect } from "@tanstack/react-router"

import { homeDashboardHref } from "@/home/home-dashboard"
import { HomePage } from "@/home/home-page"
import { homeRedirect, homeSearch, type HomeRouteSearch } from "@/home/home-tab"
import { useDocumentTitle } from "@/lib/document-title"

export const Route = createFileRoute("/_authed/_shell/_chat/")({
  validateSearch: (search: Record<string, unknown>): HomeRouteSearch =>
    homeSearch(search.tab),
  beforeLoad: async ({ location, context }) => {
    const href = homeRedirect(location.searchStr)
    if (href !== null) throw redirect({ href, replace: true })
    const home = await homeDashboardHref(
      context.queryClient,
      location.searchStr
    )
    if (home !== null) throw redirect({ href: home, replace: true })
  },
  staticData: { crumbs: [{ label: "Home" }] },
  component: HomeRoute,
})

function HomeRoute() {
  useDocumentTitle("Home - Observebase")
  const { tab } = Route.useSearch()
  const navigate = Route.useNavigate()
  return (
    <HomePage
      creating={tab === "observe"}
      onCreatingChange={(creating) =>
        void navigate({
          search: creating ? { tab: "observe" } : {},
          replace: true,
        })
      }
    />
  )
}
