import { createFileRoute } from "@tanstack/react-router"

import { RuleList } from "@/alerts/rule-list"
import { useDocumentTitle } from "@/lib/document-title"

export const Route = createFileRoute("/_authed/_shell/alerts/rules")({
  staticData: {
    crumbs: [{ label: "Alerts", to: "/alerts" }, { label: "Alert rules" }],
  },
  component: AlertRulesRoute,
})

function AlertRulesRoute() {
  useDocumentTitle("Alert rules - Observebase")
  return <RuleList />
}
