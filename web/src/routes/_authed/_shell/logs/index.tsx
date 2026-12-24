import { createFileRoute } from "@tanstack/react-router"

import { exploreEntryBeforeLoad } from "@/datasources/explore-entry"
import { validateLogsSearch } from "@/logs/search"
import { SignalHome } from "@/signals/signal-home"

export const Route = createFileRoute("/_authed/_shell/logs/")({
  validateSearch: validateLogsSearch,
  staticData: { crumbs: [{ label: "Logs" }] },
  beforeLoad: exploreEntryBeforeLoad("logs"),
  component: LogsHomeRoute,
})

function LogsHomeRoute() {
  return <SignalHome signal="logs" />
}
