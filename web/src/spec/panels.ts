import type {
  DashboardQuery,
  Dashboard,
  DataPanel,
  ExpressionQuery,
  Panel,
  PanelQuery,
  RowPanel,
} from "./observespec.gen"

export type PanelType = Panel["type"]
export type DataPanelType = DataPanel["type"]

export const dataPanelTypes: readonly DataPanelType[] = [
  "timeseries",
  "stat",
  "gauge",
  "bargauge",
  "table",
  "piechart",
  "heatmap",
  "histogram",
  "state-timeline",
  "logs",
  "barchart",
  "status-history",
  "trend",
  "xychart",
  "candlestick",
  "nodeGraph",
  "traces",
  "flamegraph",
  "geomap",
  "canvas",
  "alertlist",
]

const dataPanelTypeSet: ReadonlySet<string> = new Set(dataPanelTypes)

export function isDataPanelType(type: string): type is DataPanelType {
  return dataPanelTypeSet.has(type)
}

export function isDataPanel(panel: Panel): panel is DataPanel {
  return isDataPanelType(panel.type)
}

export function isRowPanel(panel: Panel): panel is RowPanel {
  return panel.type === "row"
}

export type LayoutPanel = Exclude<Panel, RowPanel>

export function isLayoutPanelShape(raw: unknown): raw is LayoutPanel {
  return (
    typeof raw === "object" &&
    raw !== null &&
    "id" in raw &&
    typeof raw.id === "string" &&
    "type" in raw &&
    typeof raw.type === "string" &&
    raw.type !== "row"
  )
}

export function panelTitle(panel: { id: string; title?: string }): string {
  return panel.title ?? panel.id
}

export type PanelEntry = { panel: Panel; pointer: string; row?: RowPanel }

export function allPanels(spec: Dashboard): PanelEntry[] {
  const entries: PanelEntry[] = []
  spec.panels.forEach((panel, i) => {
    entries.push({ panel, pointer: `/panels/${i}` })
    if (isRowPanel(panel)) {
      panel.panels?.forEach((child, j) => {
        entries.push({
          panel: child,
          pointer: `/panels/${i}/panels/${j}`,
          row: panel,
        })
      })
    }
  })
  return entries
}

export function findPanel(spec: Dashboard, id: string): PanelEntry | undefined {
  return allPanels(spec).find((entry) => entry.panel.id === id)
}

export type DataQuery = PanelQuery | ExpressionQuery | DashboardQuery

export function isExpressionQuery(query: DataQuery): query is ExpressionQuery {
  return "expression" in query
}

export function isDashboardQuery(query: DataQuery): query is DashboardQuery {
  return "source" in query
}

export function isPanelQuery(query: DataQuery): query is PanelQuery {
  return !isExpressionQuery(query) && !isDashboardQuery(query)
}

export function reusesPanel(panel: DataPanel): boolean {
  return panel.queries.some(isDashboardQuery)
}

export function sourcePanelOf(
  spec: Dashboard,
  panel: DataPanel
): DataPanel | undefined {
  const query = panel.queries.find(isDashboardQuery)
  if (!query) return undefined
  const source = findPanel(spec, query.source.panel)?.panel
  return source && isDataPanel(source) ? source : undefined
}

export function queryRef(query: DataQuery, index: number): string {
  return query.ref ?? String.fromCharCode(65 + index)
}
