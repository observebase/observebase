import { useCallback, useMemo, useState } from "react"

import type { FieldResolver } from "../field-config"
import type { ViewState } from "./log-controls"
import { columnValue, type DetailsMode } from "./log-row"
import {
  logsModel,
  withoutLevels,
  type Labels,
  type LogEntry,
  type LogsDisplay,
} from "./logs-model"
import type { ColumnSort, LogSelection, LogsViewProps } from "./logs-panel"

const collator = new Intl.Collator(undefined, { numeric: true })

function sortedByColumn(
  entries: readonly LogEntry[],
  sort: ColumnSort,
  fields: FieldResolver,
  zone: string | undefined
): LogEntry[] {
  const sign = sort.direction === "asc" ? 1 : -1
  return entries
    .map((entry) => ({
      entry,
      value: columnValue(entry, sort.name, fields, zone),
    }))
    .sort((a, b) => sign * collator.compare(a.value, b.value))
    .map(({ entry }) => entry)
}

export function useLogView(display: LogsDisplay) {
  const [view, setView] = useState<ViewState>({
    order: display.order,
    wrap: display.wrap,
    showTime: display.showTime,
    dedup: display.dedup,
  })
  const [synced, setSynced] = useState({
    order: display.order,
    wrap: display.wrap,
  })
  if (synced.order !== display.order || synced.wrap !== display.wrap) {
    setSynced({ order: display.order, wrap: display.wrap })
    setView((current) => ({
      ...current,
      order: display.order,
      wrap: display.wrap,
    }))
  }
  const change = useCallback(
    (next: Partial<ViewState>) =>
      setView((current) => ({ ...current, ...next })),
    []
  )
  return { view, change }
}

export function useLogEntries(
  {
    frames,
    fields,
    zone,
    display,
    columnSort = null,
    hiddenLevels,
  }: LogsViewProps,
  view: ViewState
) {
  const {
    entries: modelEntries,
    commonLabels,
    truncated,
  } = useMemo(
    () =>
      logsModel(
        frames,
        fields,
        {
          order: view.order,
          dedup: view.dedup,
          prettify: display.prettify,
          lineFields: display.lineFields,
        },
        zone
      ),
    [
      frames,
      fields,
      zone,
      view.order,
      view.dedup,
      display.prettify,
      display.lineFields,
    ]
  )
  const entries = useMemo(() => {
    const visible = withoutLevels(modelEntries, hiddenLevels)
    return columnSort === null
      ? visible
      : sortedByColumn(visible, columnSort, fields, zone)
  }, [modelEntries, hiddenLevels, columnSort, fields, zone])
  return { entries, commonLabels, truncated }
}

function detailsModeOf(display: LogsDisplay, external: boolean): DetailsMode {
  if (!display.details) return "off"
  if (external) return "external"
  return display.detailsMode === "sidebar" ? "sidebar" : "inline"
}

export function useLogSelection(
  { display, fields, selectedKey = null, onSelectedChange }: LogsViewProps,
  entries: readonly LogEntry[],
  commonLabels: Labels
) {
  const [internalKey, setInternalKey] = useState<string | null>(null)
  const detailsMode = detailsModeOf(display, onSelectedChange !== undefined)
  const selected = entries.find(
    (entry) =>
      entry.key === (detailsMode === "external" ? selectedKey : internalKey)
  )
  const selectionFor = useCallback(
    (key: string): LogSelection | null => {
      const entry = entries.find((candidate) => candidate.key === key)
      return entry
        ? {
            entry,
            streamLabels: { ...commonLabels, ...entry.labels },
            fields,
          }
        : null
    },
    [entries, commonLabels, fields]
  )
  const select = useCallback(
    (key: string | null) => {
      if (!onSelectedChange) {
        setInternalKey(key)
        return
      }
      onSelectedChange(key === null ? null : selectionFor(key))
    },
    [onSelectedChange, selectionFor]
  )
  return { detailsMode, selected, select, selectionFor }
}
