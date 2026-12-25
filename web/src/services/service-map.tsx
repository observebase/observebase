import { useMemo, useRef } from "react"
import { Link } from "@tanstack/react-router"
import { useQuery } from "@tanstack/react-query"

import { loadProblemText } from "@/api/errors"
import { useFillHeight } from "@/components/data-grid/use-fill-height"
import { useWidth } from "@/components/data-grid/use-width"
import { EmptyState } from "@/components/empty-state"
import { LoadProblem } from "@/components/load-problem"
import { Skeleton } from "@/components/ui/skeleton"
import { useDatasourceName } from "@/datasources/queries"
import { couldNotLoad } from "@/lib/copy"
import { Graph } from "@/panels/nodeGraph/node-graph-panel"

import { serviceGraph } from "./map-model"
import { serviceMapQuery } from "./queries"

const defaultHeight = 480
const graphDisplay = { layout: "layered" }

export function ServiceMap() {
  const query = useQuery(serviceMapQuery())
  const datasourceName = useDatasourceName()
  const graph = useMemo(
    () =>
      query.data === undefined
        ? undefined
        : serviceGraph(query.data, datasourceName),
    [query.data, datasourceName]
  )
  const box = useRef<HTMLDivElement>(null)
  const drawn = graph !== undefined && graph.nodes.length > 0
  const width = useWidth(box, drawn)
  const height = useFillHeight(box, drawn) ?? defaultHeight

  if (graph === undefined) {
    return query.isError ? (
      <LoadProblem
        title={couldNotLoad("the service map")}
        detail={loadProblemText(query.error)}
        retrying={query.isFetching}
        onRetry={() => void query.refetch()}
      />
    ) : (
      <Skeleton aria-busy="true" className="h-96 rounded-card" />
    )
  }
  if (!drawn) {
    return (
      <EmptyState framed title="No calls between services yet.">
        Calls appear here within about an hour of being seen in a datasource
        with traces. A call is kept for 90 days after it was last seen.
      </EmptyState>
    )
  }
  return (
    <div
      ref={box}
      className="overflow-hidden rounded-card border bg-card"
      style={{ height }}
    >
      <Graph
        nodes={graph.nodes}
        edges={graph.edges}
        note={graph.note}
        display={graphDisplay}
        width={width}
        height={height}
        nodeAction={(node) => {
          const id = graph.ids.get(node.id)
          return id === undefined ? null : (
            <Link
              to="/services/$serviceId"
              params={{ serviceId: id }}
              className="mt-1.5 inline-block underline underline-offset-4"
            >
              Open service
            </Link>
          )
        }}
      />
    </div>
  )
}
