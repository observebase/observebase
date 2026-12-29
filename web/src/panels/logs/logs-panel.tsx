import { useEffect, useId, useMemo, useState } from "react"

import { cn } from "@/lib/utils"

import type { FieldResolver } from "../field-config"
import type { PanelRenderer } from "../types"
import { LogControls, type ViewState } from "./log-controls"
import { LogDetails } from "./log-details"
import { LogList } from "./log-list"
import { labelText, LogRow, type DetailActions, type LineLook } from "./log-row"
import {
  logsDisplay,
  maxEntries,
  showsAttributes,
  type Labels,
  type LogEntry,
  type LogLevelKind,
  type logsModel,
  type LogsDisplay,
} from "./logs-model"
import { useLogAnchors } from "./use-log-anchors"
import { useMarkedLineCentering, useSelectedLineScroll } from "./use-log-scroll"
import { useLogEntries, useLogSelection, useLogView } from "./use-log-view"
import { useLogWindow } from "./use-log-window"

export { columnTemplate } from "./log-row"

export type LogSelection = {
  entry: LogEntry
  streamLabels: Labels
  fields: FieldResolver
}

export type ColumnSort = { name: string; direction: "asc" | "desc" }

export type LogsViewModel = {
  entries: readonly LogEntry[]
  selectionFor: (key: string) => LogSelection | null
}

export type NewSince = {
  isFirst: (entry: LogEntry) => boolean
  label: string
}

export type LogsViewProps = {
  panelTitle: string
  frames: Parameters<typeof logsModel>[0]
  fields: FieldResolver
  zone: string | undefined
  display: LogsDisplay
  width: number
  height: number
  detailActions?: DetailActions
  isMarked?: (entry: LogEntry) => boolean
  isNew?: (entry: LogEntry) => boolean
  newSince?: NewSince
  selectedKey?: string | null
  onSelectedChange?: (selection: LogSelection | null) => void
  detailsId?: string
  columns?: readonly string[]
  columnSort?: ColumnSort | null
  hiddenLevels?: ReadonlySet<LogLevelKind>
  onModel?: (model: LogsViewModel) => void
}

function LogNotes({
  commonLabels,
  truncated,
  order,
}: {
  commonLabels: Labels
  truncated: boolean
  order: ViewState["order"]
}) {
  const commonText = labelText(commonLabels)
  return (
    <>
      {commonText !== "" ? (
        <p
          data-logs-common-labels=""
          className="shrink-0 border-b border-border px-2 py-1.5"
        >
          <span className="text-muted-foreground">Common labels </span>
          <span className="font-mono [overflow-wrap:anywhere]">
            {commonText}
          </span>
        </p>
      ) : null}
      {truncated ? (
        <p className="shrink-0 border-b border-border px-2 py-1.5 text-muted-foreground">
          Showing the {order === "oldest" ? "oldest" : "newest"}{" "}
          {maxEntries.toLocaleString("en")} lines.
        </p>
      ) : null}
    </>
  )
}

const noLabels: Labels = {}

export function LogsView(props: LogsViewProps) {
  const { panelTitle, fields, zone, display, width, height } = props
  const { detailActions, isMarked, isNew, newSince, columns, onModel } = props
  const { view, change } = useLogView(display)
  const sidebarId = useId()
  const { entries, commonLabels, truncated } = useLogEntries(props, view)
  const levelColumn = useMemo(
    () => entries.some((entry) => entry.level !== null),
    [entries]
  )
  const { detailsMode, selected, select, selectionFor } = useLogSelection(
    props,
    entries,
    commonLabels
  )
  useEffect(() => {
    onModel?.({ entries, selectionFor })
  }, [onModel, entries, selectionFor])
  const lines = useLogWindow(entries)
  const { windowed, range } = lines
  const rendered = entries.slice(range.start, range.end)
  const [focusedKey, setFocusedKey] = useState<string | null>(null)
  const tabKey =
    [focusedKey, selected?.key].find((key) =>
      rendered.some((entry) => entry.key === key)
    ) ?? rendered[0]?.key
  const firstMarkedKey = isMarked ? entries.find(isMarked)?.key : undefined
  const dividerKey = newSince ? entries.find(newSince.isFirst)?.key : undefined
  useLogAnchors(entries, lines, { width, height })
  useSelectedLineScroll(props.selectedKey ?? null, lines)
  useMarkedLineCentering(firstMarkedKey, lines)
  const showLabels = showsAttributes(display)
  const { wrap, showTime } = view
  const { timePrecision, highlight } = display
  const look = useMemo<LineLook>(
    () => ({
      wrap,
      showTime,
      showLabels,
      timePrecision,
      highlight,
      levelColumn,
      columns,
    }),
    [wrap, showTime, showLabels, timePrecision, highlight, levelColumn, columns]
  )

  return (
    <div
      className={cn(
        "flex flex-col",
        display.fontSize === "small" ? "text-11" : "text-xs"
      )}
      style={{ width, height }}
    >
      {display.controls ? <LogControls view={view} onChange={change} /> : null}
      <LogNotes
        commonLabels={display.showCommonLabels ? commonLabels : noLabels}
        truncated={truncated}
        order={view.order}
      />
      <div className="flex min-h-0 flex-1">
        <LogList
          label={`${panelTitle} log lines`}
          count={entries.length}
          lines={lines}
          inGrid={columns !== undefined}
          onFocusRow={setFocusedKey}
        >
          {rendered.map((entry, offset) => (
            <LogRow
              key={entry.key}
              entry={entry}
              fields={fields}
              zone={zone}
              look={look}
              detailsMode={detailsMode}
              selected={entry.key === selected?.key}
              controlsId={props.detailsId ?? sidebarId}
              onSelect={select}
              marked={isMarked?.(entry) ?? false}
              arrived={isNew?.(entry) ?? false}
              divider={entry.key === dividerKey ? newSince?.label : undefined}
              detailActions={detailActions}
              commonLabels={commonLabels}
              setSize={windowed ? entries.length : undefined}
              posInSet={windowed ? range.start + offset + 1 : undefined}
              tabStop={entry.key === tabKey}
            />
          ))}
        </LogList>
        {detailsMode === "sidebar" && selected ? (
          <aside
            aria-label="Log line details"
            className="min-w-48 shrink-0 basis-2/5 overflow-auto border-l border-border"
          >
            <LogDetails
              details={selected.details}
              fields={fields}
              zone={zone}
              id={sidebarId}
              actions={detailActions?.({
                entry: selected,
                streamLabels: { ...commonLabels, ...selected.labels },
                fields,
              })}
            />
          </aside>
        ) : null}
      </div>
    </div>
  )
}

const LogsPanel: PanelRenderer = ({
  panel,
  frames,
  fields,
  zone,
  display: rawDisplay,
  width,
  height,
}) => {
  const display = useMemo(() => logsDisplay(rawDisplay), [rawDisplay])
  const settings = [
    display.order,
    display.wrap,
    display.showTime,
    display.dedup,
  ].join("|")
  return (
    <LogsView
      key={settings}
      panelTitle={panel.title}
      frames={frames}
      fields={fields}
      zone={zone}
      display={display}
      width={width}
      height={height}
    />
  )
}

export default LogsPanel
