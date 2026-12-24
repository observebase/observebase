import { createFileRoute } from "@tanstack/react-router"

import { prefetchExplorer } from "@/datasources/prefetch-explorer"
import { validateTraceSearch } from "@/traces/search"
import { TracesPage } from "@/traces/traces-page"

export const Route = createFileRoute("/_authed/_shell/traces/$datasourceUid")({
  validateSearch: validateTraceSearch,
  staticData: { crumbs: [{ label: "Traces", to: "/traces" }], pageTitle: true },
  loader: ({ context }) => prefetchExplorer(context.queryClient),
  component: TracesSourceRoute,
})

function TracesSourceRoute() {
  const { datasourceUid } = Route.useParams()
  return <TracesPage uid={datasourceUid} />
}
