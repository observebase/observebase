import { sameJson } from "@/lib/json"
import { joinNames } from "@/observebase/conversation"
import {
  displayKeysByType,
  isDashboardQuery,
  isDataPanel,
  isPanelQuery,
  queryRef,
  type DataQuery,
  type DisplayKey,
  type DisplayPanelType,
  type Threshold,
} from "@/spec"

import type { EditablePanel } from "./draft"

export type Change = { key: string; label: string }

type Fields = Record<string, unknown>

const summaryLabelCount = 3
const maxSummaryCodePoints = 500

const semanticColors = ["ok", "info", "warning", "critical"]

const coveredKeyList = [
  "queries",
  "datasource",
  "title",
  "type",
  "unit",
  "content",
  "thresholds",
  "display",
] as const

type AnyKeyOf<T> = T extends unknown ? keyof T : never

type FieldKey = Exclude<
  AnyKeyOf<EditablePanel>,
  (typeof coveredKeyList)[number]
>

const displayLabels: { [K in DisplayKey]: string } = {
  legend: "legend",
  legendValues: "legend values",
  tooltip: "tooltip",
  reduce: "calculation",
  colorMode: "color mode",
  graph: "graph",
  textMode: "text mode",
  orientation: "orientation",
  thresholdMarkers: "threshold markers",
  header: "table header",
  footer: "table footer",
  footerFields: "footer fields",
  footerCountRows: "footer row count",
  cellHeight: "cell height",
  maxRowHeight: "maximum row height",
  frameIndex: "frame",
  pagination: "pagination",
  frozenColumns: "frozen columns",
  sortBy: "sort column",
  sortDesc: "sort direction",
  typeIcons: "type icons",
  pieType: "pie type",
  calculate: "heatmap calculation",
  yScale: "y scale",
  colorScheme: "color scheme",
  colorSteps: "color steps",
  colorScale: "opacity scale",
  colorExponent: "opacity exponent",
  colorFill: "opacity color",
  colorMin: "color range start",
  colorMax: "color range end",
  colorReverse: "reversed colors",
  cellGap: "cell gap",
  cellRadius: "cell radius",
  cellUnit: "cell value unit",
  cellDecimals: "cell value decimals",
  hideBelow: "lower value filter",
  hideAbove: "upper value filter",
  bucketSize: "bucket size",
  bucketCount: "bucket count",
  mergeValues: "merged values",
  showValues: "value labels",
  wrap: "line wrap",
  showTime: "time column",
  order: "order",
  xField: "x field",
  barWidth: "bar width",
  groupWidth: "group width",
  show: "series display",
  pointSize: "point size",
  mode: "mode",
  candleStyle: "candle style",
  colorStrategy: "color strategy",
  upColor: "up color",
  downColor: "down color",
  open: "open field",
  high: "high field",
  low: "low field",
  close: "close field",
  volume: "volume field",
  layout: "layout",
  wheelZoom: "wheel zoom",
  spanSearch: "span search",
  serviceNames: "service filter",
  excludeServices: "excluded services",
  spanNames: "operation filter",
  excludeSpanNames: "excluded operations",
  minSpanDuration: "shortest span",
  maxSpanDuration: "longest span",
  matchesOnly: "matching spans only",
  criticalPathOnly: "critical path only",
  view: "map view",
  lat: "latitude",
  lon: "longitude",
  zoom: "zoom",
  location: "location source",
  latField: "latitude field",
  lonField: "longitude field",
  geohashField: "geohash field",
  sizeField: "size field",
  colorField: "color field",
  markerSize: "marker size",
  markerSizeMax: "largest marker size",
  basemap: "basemap",
  basemapTheme: "basemap theme",
  basemapLabels: "basemap labels",
  esriServer: "Esri map",
  basemapUrl: "basemap URL",
  basemapAttribution: "basemap attribution",
  basemapOpacity: "basemap opacity",
  noRepeat: "single world",
  basemapMinZoom: "basemap lowest zoom",
  basemapMaxZoom: "basemap highest zoom",
  minZoom: "lowest zoom",
  maxZoom: "highest zoom",
  fitPadding: "fit padding",
  showZoom: "zoom buttons",
  mouseWheelZoom: "mouse wheel zoom",
  showAttribution: "attribution",
  showScale: "scale bar",
  showMeasure: "measure tool",
  showDebug: "zoom and center readout",
  elements: "canvas elements",
  connections: "canvas connections",
  backgroundColor: "background color",
  backgroundImage: "background image",
  backgroundSize: "background size",
  borderColor: "border color",
  borderWidth: "border width",
  borderRadius: "border radius",
  panZoom: "pan and zoom",
  infinitePan: "pan limits",
  limit: "limit",
  sort: "sort order",
  viewMode: "view",
  query: "search",
  tags: "tags",
  keepTime: "time range",
  includeVars: "variable values",
  alignValue: "value alignment",
  allValues: "all values",
  barRadius: "bar radius",
  barStyle: "bar style",
  bucketOffset: "bucket offset",
  colorByField: "color by field",
  columnWidth: "column width",
  combine: "combined series",
  controls: "controls",
  dedup: "deduplication",
  details: "log details",
  detailsMode: "details placement",
  exemplarColor: "exemplar color",
  exemplars: "exemplars",
  feedUrl: "feed URL",
  flatColor: "flat color",
  fields: "fields",
  fitLastOnly: "fit to last layer only",
  fitLayer: "fit layer",
  fontSize: "font size",
  fullHighlight: "full bar highlight",
  graphStyle: "graph style",
  highlight: "highlight",
  includeAllFields: "all fields",
  justify: "justification",
  layers: "map layers",
  lineFields: "line fields",
  legendHideEmpty: "hidden empty legend entries",
  legendHideZero: "hidden zero legend entries",
  legendMode: "legend mode",
  legendShow: "legend columns",
  legendSortBy: "legend sort column",
  legendSortDesc: "legend sort direction",
  legendWidth: "legend width",
  maxHeight: "maximum height",
  minHeight: "minimum height",
  minWidth: "minimum width",
  namePlacement: "name placement",
  percentChange: "percent change",
  percentChangeColor: "percent change color",
  percentSize: "percent size",
  perPage: "rows per page",
  pointSizeMax: "largest point size",
  pointSizeMin: "smallest point size",
  prettify: "prettified JSON",
  rowHeight: "row height",
  rowsLayout: "bucket row layout",
  rowsValue: "bucket value field",
  series: "series",
  sharedView: "shared map view",
  showCommonLabels: "common labels",
  showAttributes: "attributes",
  showLabels: "labels",
  showUnfilled: "unfilled bar",
  sliceLabels: "slice labels",
  stack: "stacking",
  thresholdLabels: "threshold labels",
  timePrecision: "time precision",
  titleSize: "title size",
  tooltipColorScale: "tooltip color scale",
  tooltipCumulative: "cumulative tooltip",
  tooltipHideZeros: "tooltip zero values",
  tooltipHistogram: "tooltip histogram",
  tooltipMaxHeight: "tooltip maximum height",
  tooltipMaxWidth: "tooltip maximum width",
  tooltipSort: "tooltip sort order",
  valueMode: "value display",
  valueSize: "value size",
  wideLayout: "wide layout",
  xAxis: "x axis",
  xBucketLogBase: "x bucket log base",
  xBucketScale: "x bucket scale",
  xBuckets: "x buckets",
  xTickMaxLength: "x tick maximum length",
  xTickRotation: "x tick rotation",
  xTickSpacing: "x tick spacing",
  yAxis: "y axis",
  yAxisLabel: "y axis label",
  yAxisWidth: "y axis width",
  yBucketLogBase: "y bucket log base",
  yBucketScale: "y bucket scale",
  yBuckets: "y buckets",
  yDecimals: "y decimals",
  yMax: "y maximum",
  yMin: "y minimum",
  yReverse: "reversed y axis",
  yUnit: "y unit",
}

const fieldLabels: { [K in FieldKey]: string } = {
  description: "description",
  decimals: "decimals",
  min: "minimum",
  max: "maximum",
  thresholdMode: "threshold mode",
  color: "color",
  displayName: "display name",
  noValue: "no value text",
  mappings: "value mappings",
  links: "links",
  actions: "actions",
  style: "draw style",
  fill: "fill",
  lineStyle: "line style",
  lineDash: "line dash pattern",
  lineColor: "line color",
  fillColor: "fill color",
  pointColor: "point color",
  showValues: "value labels",
  stack: "stacking",
  axis: "axis",
  hidden: "hidden",
  width: "column width",
  minWidth: "minimum column width",
  align: "alignment",
  filterable: "column filter",
  inspect: "cell inspection",
  hideHeader: "column header",
  wrapHeader: "wrapped column header",
  fieldDescription: "field description",
  tooltipField: "cell tooltip field",
  tooltipPlacement: "cell tooltip placement",
  overrides: "overrides",
  transform: "transformations",
  repeat: "repeat",
  repeatDirection: "repeat direction",
  maxPerRow: "repeat width",
  timeFrom: "relative time",
  timeShift: "time shift",
  hideTimeOverride: "time override note",
  timezone: "time zone",
  interval: "minimum interval",
  maxDataPoints: "max data points",
  gridPos: "position",
  fieldMinMax: "range per field",
  colorMode: "color mode",
  colorScheme: "color scheme",
  colorBy: "color calculation",
  lineInterpolation: "line interpolation",
  lineWidth: "line width",
  points: "points",
  pointSize: "point size",
  pointShape: "point shape",
  pointStrokeWidth: "point stroke width",
  spanNulls: "connect gaps",
  axisLabel: "axis label",
  axisSoftMin: "axis soft minimum",
  axisSoftMax: "axis soft maximum",
  scale: "scale",
  logBase: "log base",
  linearThreshold: "linear threshold",
  axisCenteredZero: "centered zero",
  axisWidth: "axis width",
  axisGrid: "axis grid",
  axisBorder: "axis border",
  axisColor: "axis color",
  cell: "cell type",
  valueTransform: "value transform",
  hideInLegend: "hidden in legend",
  hideInTooltip: "hidden in tooltip",
  stackGroup: "stack group",
  fillBelowTo: "fill below to",
  insertNulls: "insert nulls",
  neutral: "neutral value",
  nullAsZero: "null as zero",
  barAlignment: "bar alignment",
  barWidthFactor: "bar width",
  barMaxWidth: "maximum bar width",
  thresholdsStyle: "thresholds style",
  id: "id",
  transparent: "transparent background",
  titleHidden: "title visibility",
  responsive: "responsive size",
  mode: "content mode",
  code: "code options",
}

const coveredKeys = new Set<string>(coveredKeyList)

function labelFor(labels: Record<string, string>, key: string): string {
  return (Object.hasOwn(labels, key) ? labels[key] : undefined) ?? key
}

function sortedUnion(a: Fields, b: Fields): string[] {
  return [...new Set([...Object.keys(a), ...Object.keys(b)])].sort()
}

function trimmed(value: unknown): unknown {
  return typeof value === "string" ? value.trim() : value
}

function queriesOf(panel: EditablePanel): DataQuery[] {
  return isDataPanel(panel) ? panel.queries : []
}

function queriesByRef(panel: EditablePanel): Map<string, DataQuery> {
  return new Map(
    queriesOf(panel).map((query, index) => [queryRef(query, index), query])
  )
}

function withoutRef(query: DataQuery): Fields {
  const rest: Fields = { ...query }
  delete rest.ref
  return rest
}

function normaliseQuery(query: DataQuery): DataQuery {
  if (!isPanelQuery(query)) return query
  const next = { ...query }
  const legend = next.legend?.trim()
  if (legend) next.legend = legend
  else delete next.legend
  return next
}

export function normalisePanel(panel: EditablePanel): EditablePanel {
  const next = structuredClone(panel)
  if (next.title !== undefined) next.title = next.title.trim()
  if (isDataPanel(next)) next.queries = next.queries.map(normaliseQuery)
  return next
}

export function queryChanged(base: DataQuery, draft: DataQuery): boolean {
  return !sameJson(
    withoutRef(normaliseQuery(base)),
    withoutRef(normaliseQuery(draft))
  )
}

function sameQueries(base: EditablePanel, draft: EditablePanel): boolean {
  if (!isDataPanel(base) || !isDataPanel(draft)) return false
  const before = base.queries
  const after = draft.queries
  return (
    before.length === after.length &&
    before.every((query, index) => {
      const other = after[index]
      return (
        other !== undefined &&
        queryRef(query, index) === queryRef(other, index) &&
        !queryChanged(query, other)
      )
    })
  )
}

function changedTopKeys(base: EditablePanel, draft: EditablePanel): string[] {
  const before: Fields = { ...base }
  const after: Fields = { ...draft }
  return sortedUnion(before, after).filter((key) => {
    if (key === "queries") return !sameQueries(base, draft)
    if (key === "title") {
      return !sameJson(trimmed(before.title), trimmed(after.title))
    }
    return !sameJson(before[key], after[key])
  })
}

function orKey(key: string, changes: Change[]): Change[] {
  return changes.length > 0 ? changes : [{ key, label: key }]
}

function queryChanges(base: EditablePanel, draft: EditablePanel): Change[] {
  const baseQueries = queriesOf(base)
  const draftQueries = queriesOf(draft)
  const single = draftQueries.length === 1
  const baseByRef = queriesByRef(base)
  const draftRefs = new Set<string>()
  const changes: Change[] = []

  draftQueries.forEach((query, index) => {
    const ref = queryRef(query, index)
    draftRefs.add(ref)
    const before = baseByRef.get(ref)
    const name = single ? "query" : `query ${ref}`
    if (before === undefined) {
      changes.push({ key: `queries.${ref}.new`, label: `new query ${ref}` })
      return
    }
    if (!isPanelQuery(before) || !isPanelQuery(query)) {
      if (!sameJson(withoutRef(before), withoutRef(query))) {
        const reuses = isDashboardQuery(before) || isDashboardQuery(query)
        changes.push({
          key: `queries.${ref}.${reuses ? "source" : "expression"}`,
          label: `${reuses ? "reused panel" : "expression"} ${ref}`,
        })
      }
      return
    }
    if (!sameJson(before.query, query.query)) {
      changes.push({ key: `queries.${ref}.query`, label: name })
    }
    if (
      !sameJson(
        before.legend?.trim() || undefined,
        query.legend?.trim() || undefined
      )
    ) {
      changes.push({
        key: `queries.${ref}.legend`,
        label: single ? "legend" : `legend ${ref}`,
      })
    }
    if (!sameJson(before.datasource, query.datasource)) {
      changes.push({
        key: `queries.${ref}.datasource`,
        label: `${name} datasource`,
      })
    }
    const options = (value: DataQuery) =>
      Object.fromEntries(
        Object.entries(withoutRef(value)).filter(
          ([key]) => key !== "query" && key !== "legend" && key !== "datasource"
        )
      )
    if (!sameJson(options(before), options(query))) {
      changes.push({ key: `queries.${ref}.options`, label: `${name} options` })
    }
  })

  baseQueries.forEach((query, index) => {
    const ref = queryRef(query, index)
    if (!draftRefs.has(ref)) {
      changes.push({
        key: `queries.${ref}.removed`,
        label: `removed query ${ref}`,
      })
    }
  })
  return changes
}

function stepsOf(panel: EditablePanel): Threshold[] {
  return ("thresholds" in panel ? panel.thresholds : undefined) ?? []
}

function thresholdChanges(base: EditablePanel, draft: EditablePanel): Change[] {
  const before = stepsOf(base)
  const after = stepsOf(draft)
  const valued = (steps: Threshold[]) =>
    steps.filter((step) => step.value !== undefined)
  const changes: Change[] = []

  for (const color of semanticColors) {
    const values = (steps: Threshold[]) =>
      valued(steps)
        .filter((step) => step.color === color)
        .map((step) => step.value)
    if (!sameJson(values(before), values(after))) {
      changes.push({ key: `thresholds.${color}`, label: `${color} threshold` })
    }
  }

  const hex = (steps: Threshold[]) =>
    valued(steps).filter((step) => !semanticColors.includes(step.color))
  if (!sameJson(hex(before), hex(after))) {
    changes.push({ key: "thresholds.hex", label: "threshold" })
  }

  const baseStep = (steps: Threshold[]) =>
    steps[0]?.value === undefined ? steps[0] : undefined
  if (!sameJson(baseStep(before), baseStep(after))) {
    changes.push({ key: "thresholds.base", label: "base color" })
  }
  return changes
}

function displayOf(panel: EditablePanel): Fields {
  return "display" in panel ? { ...panel.display } : {}
}

function displayChanges(base: EditablePanel, draft: EditablePanel): Change[] {
  const before = displayOf(base)
  const after = displayOf(draft)
  return sortedUnion(before, after)
    .filter((key) => !sameJson(before[key], after[key]))
    .map((key) => ({
      key: `display.${key}`,
      label: labelFor(displayLabels, key),
    }))
}

export function panelChanges(
  base: EditablePanel,
  draft: EditablePanel
): Change[] {
  const changed = new Set(changedTopKeys(base, draft))
  const changes: Change[] = []

  if (changed.has("queries")) {
    changes.push(...orKey("queries", queryChanges(base, draft)))
  }

  const simple: [string, string][] = [
    ["datasource", "datasource"],
    ["title", "title"],
    ["type", "panel type"],
    ["unit", "unit"],
    ["content", "content"],
  ]
  for (const [key, label] of simple) {
    if (changed.has(key)) changes.push({ key, label })
  }

  if (changed.has("thresholds")) {
    changes.push(...orKey("thresholds", thresholdChanges(base, draft)))
  }
  if (changed.has("display")) {
    changes.push(...orKey("display", displayChanges(base, draft)))
  }

  for (const key of changed) {
    if (!coveredKeys.has(key)) {
      changes.push({ key, label: labelFor(fieldLabels, key) })
    }
  }
  return changes
}

export type Overlap = Change & {
  theirs?: string | undefined
  yours?: string | undefined
}

const shownValueKeys = ["title", "datasource", "type", "unit"]

function shownValue(panel: EditablePanel, key: string): string | undefined {
  if (!shownValueKeys.includes(key)) return undefined
  const fields: Fields = { ...panel }
  const value = fields[key]
  return typeof value === "string" ? value : ""
}

const queryKey = /^queries\.(.+)\.([a-z]+)$/

function touchSameValue(a: string, b: string): boolean {
  if (a === b) return true
  if (a.startsWith("thresholds") && b.startsWith("thresholds")) return true
  const [, refA, partA] = queryKey.exec(a) ?? []
  const [, refB, partB] = queryKey.exec(b) ?? []
  const wholeQuery = [partA, partB].some(
    (part) => part === "new" || part === "removed"
  )
  return refA !== undefined && refA === refB && wholeQuery
}

export function overlappingChanges(
  base: EditablePanel,
  draft: EditablePanel,
  latest: EditablePanel
): Overlap[] {
  const theirs = panelChanges(base, latest)
  const stillDiffers = panelChanges(latest, draft)
  return panelChanges(base, draft)
    .filter(({ key }) =>
      [theirs, stillDiffers].every((changes) =>
        changes.some((change) => touchSameValue(change.key, key))
      )
    )
    .map((change) => ({
      ...change,
      theirs: shownValue(latest, change.key),
      yours: shownValue(draft, change.key),
    }))
}

export function changeSummary(changes: readonly Change[]): string {
  const n = changes.length
  if (n === 0) return "No changes"
  const shown = changes
    .slice(0, summaryLabelCount)
    .map((change) => change.label)
    .join(", ")
  const more =
    n > summaryLabelCount ? `, and ${n - summaryLabelCount} more` : ""
  return `${n} ${n === 1 ? "change" : "changes"}: ${shown}${more}`
}

export function defaultSaveSummary(
  changes: readonly Change[],
  title: string
): string {
  const names = joinNames(
    changes.slice(0, summaryLabelCount).map((change) => change.label)
  )
  const more = changes.length > summaryLabelCount ? " and more" : ""
  return Array.from(`Changed ${names}${more} in "${title.trim()}"`)
    .slice(0, maxSummaryCodePoints)
    .join("")
}

function changedKeys(base: Fields, draft: Fields): string[] {
  return sortedUnion(base, draft).filter(
    (key) => !sameJson(base[key], draft[key])
  )
}

function withKeysOf<T extends object>(
  latest: T,
  draft: object,
  keys: readonly string[]
): T {
  const after: Fields = { ...draft }
  const result = structuredClone(latest)
  for (const key of keys) {
    if (Object.hasOwn(after, key)) {
      Object.assign(result, { [key]: structuredClone(after[key]) })
    } else {
      Reflect.deleteProperty(result, key)
    }
  }
  return result
}

function rebaseQuery(
  base: DataQuery,
  draft: DataQuery,
  latest: DataQuery
): DataQuery {
  if (!queryChanged(base, draft)) return latest
  if (!isPanelQuery(base) || !isPanelQuery(draft) || !isPanelQuery(latest)) {
    return draft
  }
  return withKeysOf(
    latest,
    draft,
    changedKeys(
      withoutRef(normaliseQuery(base)),
      withoutRef(normaliseQuery(draft))
    )
  )
}

function rebaseQueries(
  base: EditablePanel,
  draft: EditablePanel,
  latest: EditablePanel
): DataQuery[] {
  if (sameQueries(base, latest)) return structuredClone(queriesOf(draft))
  const before = queriesByRef(base)
  const yours = queriesByRef(draft)
  const theirs = queriesByRef(latest)
  const merged: [string, DataQuery][] = []
  for (const [ref, query] of theirs) {
    const old = before.get(ref)
    const mine = yours.get(ref)
    if (mine !== undefined) {
      merged.push([ref, old ? rebaseQuery(old, mine, query) : mine])
    } else if (old === undefined) merged.push([ref, query])
  }
  for (const [ref, query] of yours) {
    const old = before.get(ref)
    if (!theirs.has(ref) && (!old || queryChanged(old, query))) {
      merged.push([ref, query])
    }
  }
  return merged.map(([ref, query], index) =>
    queryRef(query, index) === ref
      ? structuredClone(query)
      : { ...structuredClone(query), ref }
  )
}

function rebaseDisplay(
  base: EditablePanel,
  draft: EditablePanel,
  latest: EditablePanel,
  type: DisplayPanelType
): Fields {
  const allowed: readonly string[] = displayKeysByType[type] ?? []
  const theirs = Object.fromEntries(
    Object.entries(displayOf(latest)).filter(([key]) => allowed.includes(key))
  )
  const yours = displayOf(draft)
  return withKeysOf(theirs, yours, changedKeys(displayOf(base), yours))
}

export function rebasePanel(
  base: EditablePanel,
  draft: EditablePanel,
  latest: EditablePanel
): EditablePanel {
  const changed = changedTopKeys(base, draft)
  const result = withKeysOf(latest, draft, changed)
  if (changed.includes("queries") && isDataPanel(result)) {
    result.queries = rebaseQueries(base, draft, latest)
  }
  if (changed.includes("display") && result.type !== "text") {
    const display = rebaseDisplay(base, draft, latest, result.type)
    if (Object.keys(display).length === 0) delete result.display
    else result.display = display
  }
  return result
}
