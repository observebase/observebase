import { componentSchemas } from "@/api/schema.zod.gen"
import type { WireFrame } from "@/dashboards/queries"
import { encodePills, type NewPill } from "@/logs/pills"
import { fixture } from "@/test/api-fixtures"
import { appEditor, renderApp, type AppRoutes } from "@/test/app-router"
import { pageOf } from "@/test/paged"
import { frame, str, t0 } from "@/test/panel-frames"
import { panelData } from "@/test/panel-render"

const sources = [
  { uid: "loki", type: "loki", name: "Loki" },
  { uid: "es", type: "elasticsearch", name: "Search", index: "logs-*" },
  { uid: "ch", type: "clickhouse", name: "House" },
  {
    uid: "lucene",
    type: "opensearch",
    name: "Lucene search",
    index: "logs-*",
    query_language: "lucene" as const,
  },
].map((source) =>
  fixture(componentSchemas.DatasourceStatus, {
    source: "file",
    healthy: true,
    health_state: "healthy",
    audience: "everyone",
    ...source,
  })
)

const oneLine = [
  frame([
    { name: "@timestamp", type: "time", values: [t0] },
    str("message", ["payment failed"]),
  ]),
]

export function openLogs(
  uid: string,
  query: string,
  {
    frames = oneLine,
    pills = [],
    routes = {},
    address = {},
  }: {
    frames?: WireFrame[]
    pills?: NewPill[]
    routes?: AppRoutes
    address?: Record<string, string>
  } = {}
) {
  const f = encodePills(pills.map((pill, id) => ({ ...pill, id: String(id) })))
  const search = new URLSearchParams({
    q: query,
    ...(f === undefined ? {} : { f }),
    ...address,
  })
  return renderApp(`/logs/${uid}?${search.toString()}`, {
    principal: appEditor,
    routes: {
      "GET /datasources": pageOf("datasources", sources),
      [`POST /datasources/${uid}/query`]: panelData(frames, { rows: 1 }),
      [`GET /datasources/${uid}/labels`]: {
        datasource: uid,
        labels: ["app", "level"],
        truncated: false,
      },
      ...routes,
    },
  })
}

export type LogsApp = ReturnType<typeof openLogs>

export function lastLogsQuery(app: LogsApp, uid: string): unknown {
  return app.sent("POST", `/datasources/${uid}/query`).at(-1)?.body
}
