import { useQuery } from "@tanstack/react-query"
import { useRouteContext } from "@tanstack/react-router"

import { useDatasources } from "@/datasources/queries"
import { roleAtLeast } from "@/lib/roles"
import { useAgentInfo } from "@/observebase/queries"
import { dashboardTitlesQuery } from "@/shell/palette-queries"

import { examplePrompts, noDashboards, questionPrompts } from "./examples"

export function useExamples() {
  const agent = useAgentInfo()
  const datasources = useDatasources()
  const dashboards = useQuery(dashboardTitlesQuery())
  const { principal } = useRouteContext({ from: "/_authed" })

  const types = (datasources.data ?? [])
    .filter((d) => d.healthy)
    .map((d) => d.type)
  const examples = examplePrompts({
    types,
    dashboards: dashboards.data ?? noDashboards,
    canBuild: roleAtLeast(principal.role, "editor"),
    userId: principal.id,
  })
  return {
    examples,
    questions: questionPrompts({ types }),
    agentReady: !agent.isPending && agent.data?.available !== false,
    agentOff: agent.data?.available === false,
  }
}
