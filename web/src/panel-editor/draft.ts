import {
  dataPanelTypes,
  displayKeysByType,
  instantPanelTypes,
  isDataPanel,
  isPanelQuery,
  queryRef,
  type DashlistPanel,
  type DataPanel,
  type DataPanelType,
  type DataQuery,
  type NewsPanel,
  type Panel,
  type PanelQuery,
  type TextPanel,
  type Threshold,
  type Unit,
} from "@/spec"

import { optionDefault } from "./field-options/values"

export type EditablePanel = DataPanel | TextPanel | DashlistPanel | NewsPanel

export function isEditableShape(raw: unknown): raw is EditablePanel {
  if (typeof raw !== "object" || raw === null) return false
  if (!("id" in raw) || typeof raw.id !== "string") return false
  if (!("gridPos" in raw) || typeof raw.gridPos !== "object") return false
  if (raw.gridPos === null || !("type" in raw)) return false
  const type = raw.type
  if (type === "text")
    return "content" in raw && typeof raw.content === "string"
  if (type === "dashlist" || type === "news") return true
  return (
    dataPanelTypes.some((dataType) => dataType === type) &&
    "queries" in raw &&
    Array.isArray(raw.queries)
  )
}

export function isEditablePanel(panel: Panel): panel is EditablePanel {
  return (
    isDataPanel(panel) ||
    panel.type === "text" ||
    panel.type === "dashlist" ||
    panel.type === "news"
  )
}

export type EditorDraft = {
  baseVersion: number
  base: EditablePanel
  panel: EditablePanel
}

export function startDraft(version: number, panel: EditablePanel): EditorDraft {
  return { baseVersion: version, base: panel, panel: structuredClone(panel) }
}

export type DraftAction =
  | { type: "setQuery"; index: number; query: string }
  | { type: "setLegend"; index: number; legend: string }
  | { type: "setQueryDatasource"; index: number; uid: string | null }
  | { type: "setExemplar"; index: number; exemplar: boolean }
  | { type: "setPanelDatasource"; uid: string }
  | { type: "addQuery" }
  | { type: "removeQuery"; index: number }
  | { type: "setType"; panelType: DataPanelType }
  | { type: "setUnit"; unit: Unit | null }
  | { type: "setThresholds"; thresholds: Threshold[] | null }
  | { type: "setTitle"; title: string }
  | { type: "setDisplay"; key: string; value: unknown }
  | { type: "setOption"; key: string; value: unknown }
  | { type: "setContent"; content: string }
  | { type: "replace"; panel: EditablePanel }
  | { type: "reset" }
  | { type: "rebase"; version: number; panel: EditablePanel }

export const maxQueries = 26

function displayKeysFor(type: DataPanelType): readonly string[] {
  return displayKeysByType[type] ?? []
}

export function runsAsRange(
  query: DataQuery,
  panelType: DataPanelType
): boolean {
  return (
    isPanelQuery(query) &&
    query.instant !== true &&
    !instantPanelTypes.includes(panelType)
  )
}

export function nextRef(queries: readonly DataQuery[]): string {
  const used = new Set(queries.map((query, index) => queryRef(query, index)))
  for (let i = 0; ; i++) {
    const candidate = i < 26 ? String.fromCharCode(65 + i) : `Q${i + 1}`
    if (!used.has(candidate)) return candidate
  }
}

export function activeQueryIndex(
  queries: readonly DataQuery[],
  activeRef: string
): number {
  return Math.max(
    0,
    queries.findIndex((query, index) => queryRef(query, index) === activeRef)
  )
}

function withDraftPanel(state: EditorDraft, panel: EditablePanel): EditorDraft {
  return { ...state, panel }
}

function editData(
  state: EditorDraft,
  edit: (panel: DataPanel) => void
): EditorDraft {
  if (!isDataPanel(state.panel)) return state
  const panel = structuredClone(state.panel)
  edit(panel)
  return withDraftPanel(state, panel)
}

function editQuery(
  state: EditorDraft,
  index: number,
  edit: (query: PanelQuery) => void
): EditorDraft {
  const target = isDataPanel(state.panel) ? state.panel.queries[index] : null
  if (!target || !isPanelQuery(target)) return state
  return editData(state, (panel) => {
    const query = panel.queries[index]
    if (query !== undefined && isPanelQuery(query)) edit(query)
  })
}

function addQuery(panel: DataPanel) {
  const position = panel.queries.length
  const ref = nextRef(panel.queries)
  panel.queries.push(
    ref === queryRef({ query: "" }, position)
      ? { query: "" }
      : { ref, query: "" }
  )
}

function removeQuery(panel: DataPanel, index: number) {
  panel.queries.forEach((query, i) => {
    if (i > index) query.ref = queryRef(query, i)
  })
  panel.queries.splice(index, 1)
}

function setDisplay(
  panel: DataPanel | DashlistPanel | NewsPanel,
  key: string,
  value: unknown
) {
  const display: Record<string, unknown> = { ...panel.display }
  if (value === undefined) Reflect.deleteProperty(display, key)
  else display[key] = structuredClone(value)
  if (Object.keys(display).length === 0) delete panel.display
  else panel.display = display
}

function setOption(panel: DataPanel, key: string, value: unknown) {
  if (value === undefined || value === optionDefault(key)) {
    Reflect.deleteProperty(panel, key)
  } else {
    Reflect.set(panel, key, value)
  }
}

function setType(panel: DataPanel, type: DataPanelType) {
  panel.type = type
  const allowed = new Set<string>(displayKeysFor(type))
  const kept = Object.entries({ ...panel.display }).filter(([key]) =>
    allowed.has(key)
  )
  if (kept.length === 0) delete panel.display
  else panel.display = Object.fromEntries(kept)
}

export function draftReducer(
  state: EditorDraft,
  action: DraftAction
): EditorDraft {
  switch (action.type) {
    case "setQuery":
      return editQuery(state, action.index, (query) => {
        query.query = action.query
      })
    case "setLegend":
      return editQuery(state, action.index, (query) => {
        if (action.legend === "") delete query.legend
        else query.legend = action.legend
      })
    case "setQueryDatasource":
      return editQuery(state, action.index, (query) => {
        if (action.uid === null) delete query.datasource
        else query.datasource = action.uid
      })
    case "setExemplar":
      return editQuery(state, action.index, (query) => {
        if (action.exemplar) query.exemplar = true
        else delete query.exemplar
      })
    case "setPanelDatasource":
      return editData(state, (panel) => {
        panel.datasource = action.uid
      })
    case "addQuery":
      if (
        !isDataPanel(state.panel) ||
        state.panel.queries.length >= maxQueries
      ) {
        return state
      }
      return editData(state, addQuery)
    case "removeQuery":
      if (
        !isDataPanel(state.panel) ||
        state.panel.queries.length < 2 ||
        !state.panel.queries[action.index]
      ) {
        return state
      }
      return editData(state, (panel) => removeQuery(panel, action.index))
    case "setType":
      return editData(state, (panel) => setType(panel, action.panelType))
    case "setUnit":
      return editData(state, (panel) => {
        if (action.unit === null) delete panel.unit
        else panel.unit = action.unit
      })
    case "setThresholds":
      return editData(state, (panel) => {
        if (action.thresholds === null || action.thresholds.length === 0) {
          delete panel.thresholds
        } else {
          panel.thresholds = structuredClone(action.thresholds)
        }
      })
    case "setTitle": {
      const panel = structuredClone(state.panel)
      if (action.title.trim() === "" && state.base.title === undefined) {
        delete panel.title
      } else {
        panel.title = action.title
      }
      return withDraftPanel(state, panel)
    }
    case "setDisplay": {
      if (state.panel.type === "text") return state
      const panel = structuredClone(state.panel)
      setDisplay(panel, action.key, action.value)
      return withDraftPanel(state, panel)
    }
    case "setOption":
      return editData(state, (panel) =>
        setOption(panel, action.key, action.value)
      )
    case "setContent": {
      if (state.panel.type !== "text") return state
      const panel = structuredClone(state.panel)
      panel.content = action.content
      return withDraftPanel(state, panel)
    }
    case "replace":
      return withDraftPanel(state, structuredClone(action.panel))
    case "reset":
      return withDraftPanel(state, structuredClone(state.base))
    case "rebase":
      return startDraft(action.version, action.panel)
  }
}
