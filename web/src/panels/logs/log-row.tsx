import { memo, useId, useMemo, useState, type ReactNode } from "react"

import { cn } from "@/lib/utils"

import type { FieldResolver } from "../field-config"
import { thresholdIcons } from "../thresholds"
import { LogDetails } from "./log-details"
import {
  breaksLines,
  detailText,
  formatLogTime,
  messageTokens,
  type Labels,
  type LogEntry,
  type LogLevelKind,
  type MessageToken,
  type TimePrecision,
} from "./logs-model"
import type { LogSelection } from "./logs-panel"

const levelIcons = {
  error: thresholdIcons.critical,
  warning: thresholdIcons.warning,
  info: thresholdIcons.info,
} as const

const levelColors: Record<LogLevelKind, string> = {
  error: "text-status-critical",
  warning: "text-status-warning",
  info: "text-threshold-info",
  other: "",
}

const tokenClasses: Record<MessageToken["kind"], string> = {
  text: "",
  key: "text-syntax-keyword",
  string: "text-syntax-string",
  number: "text-syntax-number",
  level: "font-semibold",
}

const timeColumnWidth = "176px"
const levelColumnWidth = "minmax(4.5rem,92px)"
const fieldColumnWidth = "minmax(3rem,100px)"
const messageColumnWidth = "minmax(min(14rem,40%),1fr)"

export function columnTemplate(layout: {
  showTime: boolean
  levelColumn: boolean
  count: number
}): string {
  return [
    layout.showTime ? timeColumnWidth : null,
    layout.levelColumn ? levelColumnWidth : null,
    ...Array.from({ length: layout.count }, () => fieldColumnWidth),
    messageColumnWidth,
  ]
    .filter((width) => width !== null)
    .join(" ")
}

export function columnValue(
  entry: LogEntry,
  name: string,
  fields: FieldResolver,
  zone: string | undefined
): string {
  const detail = entry.details.find((candidate) => candidate.name === name)
  return detail === undefined ? "" : detailText(fields, detail, zone)
}

export function labelText(labels: Labels): string {
  return Object.entries(labels)
    .map(([name, value]) => `${name}=${value}`)
    .join(" ")
}

function Message({ text, highlight }: { text: string; highlight: boolean }) {
  const tokens = useMemo(
    () => (highlight ? messageTokens(text) : null),
    [text, highlight]
  )
  if (!tokens) return text
  return tokens.map((token, index) => (
    <span key={index} className={tokenClasses[token.kind]}>
      {token.text}
    </span>
  ))
}

export type DetailsMode = "off" | "inline" | "sidebar" | "external"

export type DetailActions = (selection: LogSelection) => ReactNode

export type LineLook = {
  wrap: boolean
  showTime: boolean
  showLabels: boolean
  timePrecision: TimePrecision | undefined
  highlight: boolean
  levelColumn: boolean
  columns: readonly string[] | undefined
}

type LineProps = {
  entry: LogEntry
  fields: FieldResolver
  zone: string | undefined
  look: LineLook
  marked: boolean
  arrived: boolean
}

type RowProps = LineProps & {
  detailsMode: DetailsMode
  selected: boolean
  controlsId: string
  onSelect: (key: string | null) => void
  divider: string | undefined
  detailActions: DetailActions | undefined
  commonLabels: Labels
  setSize: number | undefined
  posInSet: number | undefined
  tabStop: boolean
}

const rowButtonClasses =
  "flex min-h-7 w-full items-start gap-2 px-2 py-1 text-left outline-none @max-xl:flex-wrap @max-xl:gap-y-0"

const gridRowClasses =
  "grid min-h-7 w-full items-start gap-x-2 px-2 py-1 text-left outline-none"

function TimeCell({
  time,
  precision,
  zone,
}: {
  time: number | null
  precision: TimePrecision | undefined
  zone: string | undefined
}) {
  return (
    <span className="shrink-0 font-mono leading-5 text-muted-foreground tabular-nums">
      {time === null ? (
        "-"
      ) : (
        <time dateTime={new Date(time).toISOString()}>
          {formatLogTime(time, precision, zone)}
        </time>
      )}
    </span>
  )
}

function LabelsCell({ labels }: { labels: Labels }) {
  if (Object.keys(labels).length === 0) return null
  return (
    <span
      data-logs-labels=""
      className="max-w-[40%] shrink-0 truncate font-mono leading-5 text-muted-foreground"
    >
      {labelText(labels)}
    </span>
  )
}

function LevelCell({
  level,
  inGrid,
}: {
  level: LogEntry["level"]
  inGrid: boolean
}) {
  const kind = level?.kind ?? "other"
  const Icon = kind === "other" ? null : levelIcons[kind]
  return (
    <span
      data-logs-level=""
      title={level?.word}
      className={cn(
        "flex shrink-0 items-center gap-1 leading-5",
        inGrid ? "min-w-0" : "w-[4.5rem]",
        kind === "other" ? "text-muted-foreground" : "text-foreground"
      )}
    >
      {Icon ? (
        <Icon
          className={cn("size-3 shrink-0", levelColors[kind])}
          aria-hidden="true"
        />
      ) : null}
      <span className="truncate">{level?.word}</span>
    </span>
  )
}

function MessageCells({
  entry,
  wrap,
  highlight,
  marked,
  arrived,
}: {
  entry: LogEntry
  wrap: boolean
  highlight: boolean
  marked: boolean
  arrived: boolean
}) {
  const wraps = wrap || breaksLines(entry.message)
  return (
    <>
      <span
        data-logs-message=""
        className={cn(
          "min-w-0 flex-1 font-mono leading-5 text-foreground",
          wraps ? "[overflow-wrap:anywhere] whitespace-pre-wrap" : "truncate"
        )}
      >
        <Message text={entry.message} highlight={highlight} />
      </span>
      {marked ? <span className="sr-only">Selected line</span> : null}
      {arrived ? <span className="sr-only">, new</span> : null}
      {entry.repeats > 1 ? (
        <span
          data-logs-repeats=""
          className="shrink-0 leading-5 text-muted-foreground tabular-nums"
        >
          Repeated {entry.repeats} times
        </span>
      ) : null}
    </>
  )
}

function LogLine({ entry, fields, zone, look, marked, arrived }: LineProps) {
  const { columns } = look
  const time = look.showTime ? (
    <TimeCell time={entry.time} precision={look.timePrecision} zone={zone} />
  ) : null
  const labels = look.showLabels ? <LabelsCell labels={entry.labels} /> : null
  const level = look.levelColumn ? (
    <LevelCell level={entry.level} inGrid={columns !== undefined} />
  ) : null
  const message = (
    <MessageCells
      entry={entry}
      wrap={look.wrap}
      highlight={look.highlight}
      marked={marked}
      arrived={arrived}
    />
  )
  return columns === undefined ? (
    <>
      {time}
      {labels}
      {level}
      <span className="flex min-w-0 flex-1 items-start gap-2 @max-xl:basis-full">
        {message}
      </span>
    </>
  ) : (
    <>
      {time}
      {level}
      {columns.map((name) => {
        const value = columnValue(entry, name, fields, zone)
        return (
          <span
            key={name}
            data-logs-column={name}
            title={value}
            className="truncate font-mono leading-5 text-muted-foreground"
          >
            {value}
          </span>
        )
      })}
      <span className="flex min-w-0 items-start gap-2">
        {labels}
        {message}
      </span>
    </>
  )
}

function rowBox({ columns, showTime, levelColumn }: LineLook) {
  if (columns === undefined) return { classes: rowButtonClasses }
  return {
    classes: gridRowClasses,
    style: {
      gridTemplateColumns: columnTemplate({
        showTime,
        levelColumn,
        count: columns.length,
      }),
    },
  }
}

function Divider({ label }: { label: string }) {
  return (
    <div
      role="separator"
      aria-label={label}
      className="flex items-center gap-2 px-2 py-1 text-muted-foreground"
    >
      <span aria-hidden="true" className="h-px flex-1 bg-ring" />
      <span aria-hidden="true">{label}</span>
    </div>
  )
}

function PlainRow({ line }: { line: LineProps }) {
  const { classes, style } = rowBox(line.look)
  return (
    <div className={classes} style={style}>
      <LogLine {...line} />
    </div>
  )
}

function RowButton({
  expanded,
  controls,
  onToggle,
  tabStop,
  line,
}: {
  expanded: boolean
  controls: string
  onToggle: () => void
  tabStop: boolean
  line: LineProps
}) {
  const { classes, style } = rowBox(line.look)
  return (
    <button
      type="button"
      tabIndex={tabStop ? 0 : -1}
      aria-expanded={expanded}
      aria-controls={expanded ? controls : undefined}
      onClick={onToggle}
      style={style}
      className={cn(
        classes,
        "hover:bg-selection focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset aria-expanded:bg-selection"
      )}
    >
      <LogLine {...line} />
    </button>
  )
}

export const LogRow = memo(function LogRow({
  detailsMode,
  selected,
  controlsId,
  onSelect,
  divider,
  detailActions,
  commonLabels,
  setSize,
  posInSet,
  tabStop,
  ...line
}: RowProps) {
  const { entry, fields, zone, marked, arrived } = line
  const [open, setOpen] = useState(false)
  const detailsId = useId()
  const controlled = detailsMode === "sidebar" || detailsMode === "external"
  return (
    <li
      data-level={entry.level?.kind ?? "other"}
      data-key={entry.key}
      data-marked={marked ? "" : undefined}
      data-new={arrived ? "" : undefined}
      aria-setsize={setSize}
      aria-posinset={posInSet}
      className={cn(
        "relative isolate border-b border-border before:pointer-events-none before:absolute before:inset-0 before:-z-10 before:bg-selection",
        setSize === undefined &&
          "[contain-intrinsic-size:auto_28px] [content-visibility:auto]",
        marked || arrived
          ? "before:opacity-100"
          : "before:opacity-0 before:transition-opacity before:duration-(--duration-panel) before:ease-out"
      )}
    >
      {divider === undefined ? null : <Divider label={divider} />}
      {detailsMode === "off" ? (
        <PlainRow line={line} />
      ) : (
        <RowButton
          expanded={controlled ? selected : open}
          controls={controlled ? controlsId : detailsId}
          onToggle={() =>
            controlled
              ? onSelect(selected ? null : entry.key)
              : setOpen((current) => !current)
          }
          tabStop={tabStop}
          line={line}
        />
      )}
      {detailsMode === "inline" && open ? (
        <LogDetails
          details={entry.details}
          fields={fields}
          zone={zone}
          id={detailsId}
          actions={detailActions?.({
            entry,
            streamLabels: { ...commonLabels, ...entry.labels },
            fields,
          })}
        />
      ) : null}
    </li>
  )
})
