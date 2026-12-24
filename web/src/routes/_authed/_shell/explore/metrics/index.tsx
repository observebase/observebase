import { createFileRoute } from "@tanstack/react-router"

import { exploreEntryBeforeLoad } from "@/datasources/explore-entry"
import { validateMetricsSearch } from "@/metrics/search"
import { SignalHome } from "@/signals/signal-home"

export const Route = createFileRoute("/_authed/_shell/explore/metrics/")({
  validateSearch: validateMetricsSearch,
  staticData: { crumbs: [{ label: "Metrics" }] },
  beforeLoad: exploreEntryBeforeLoad("metrics"),
  component: MetricsHomeRoute,
})

function MetricsHomeRoute() {
  return <SignalHome signal="metrics" />
}
