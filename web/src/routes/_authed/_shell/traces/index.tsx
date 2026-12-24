import { createFileRoute } from "@tanstack/react-router"

import { exploreEntryBeforeLoad } from "@/datasources/explore-entry"
import { validateTraceSearch } from "@/traces/search"
import { SignalHome } from "@/signals/signal-home"

export const Route = createFileRoute("/_authed/_shell/traces/")({
  validateSearch: validateTraceSearch,
  staticData: { crumbs: [{ label: "Traces" }] },
  beforeLoad: exploreEntryBeforeLoad("traces"),
  component: TracesHomeRoute,
})

function TracesHomeRoute() {
  return <SignalHome signal="traces" />
}
