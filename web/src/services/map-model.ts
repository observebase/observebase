import { formatDateTime } from "@/lib/time"
import {
  maxNodes,
  type GraphEdge,
  type GraphNode,
} from "@/panels/nodeGraph/graph-model"

import type { ServiceMapData } from "./queries"

export type ServiceGraph = {
  nodes: GraphNode[]
  edges: GraphEdge[]
  ids: Map<string, string>
  note: string | null
}

export function serviceGraph(
  { services, dependencies, truncated }: ServiceMapData,
  datasourceName: (uid: string) => string
): ServiceGraph {
  const byId = new Map(services.map((service) => [service.id, service]))
  const drawn = new Set<string>()
  const edges: GraphEdge[] = []
  const calls = new Map<string, number>()
  const calledBy = new Map<string, number>()
  const add = (counts: Map<string, number>, id: string) =>
    counts.set(id, (counts.get(id) ?? 0) + 1)

  for (const dependency of dependencies) {
    const caller = byId.get(dependency.caller_id)
    const callee = byId.get(dependency.callee_id)
    if (caller === undefined || callee === undefined) continue
    const grown = new Set([...drawn, caller.id, callee.id])
    if (grown.size > maxNodes) continue
    for (const id of grown) drawn.add(id)
    add(calls, caller.id)
    add(calledBy, callee.id)
    edges.push({
      id: `${caller.id}:${callee.id}`,
      source: caller.name,
      target: callee.name,
      mainStat: null,
      secondaryStat: null,
      details: [
        { name: "Last seen", text: formatDateTime(dependency.last_seen_at) },
        { name: "First seen", text: formatDateTime(dependency.first_seen_at) },
        {
          name: "Datasource",
          text: dependency.datasource_uids.map(datasourceName).join(", "),
        },
      ],
      thickness: 1,
      color: null,
    })
  }

  const shown = services.filter((service) => drawn.has(service.id))
  const cut = truncated || shown.length < services.length
  return {
    nodes: shown.map((service) => ({
      id: service.name,
      title: service.name,
      subtitle: service.owner?.name ?? "",
      mainStat: null,
      secondaryStat: null,
      arcs: [],
      details: [
        { name: "Calls", text: String(calls.get(service.id) ?? 0) },
        { name: "Called by", text: String(calledBy.get(service.id) ?? 0) },
      ],
      color: "var(--muted-foreground)",
      loops: 0,
    })),
    edges,
    ids: new Map(shown.map((service) => [service.name, service.id])),
    note: cut
      ? `Showing ${String(shown.length)} services with the calls seen most recently.`
      : null,
  }
}
