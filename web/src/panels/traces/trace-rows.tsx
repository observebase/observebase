import type { CSSProperties } from "react"
import { ChevronDownIcon, ChevronRightIcon } from "lucide-react"

import { Button } from "@/components/ui/button"
import { cn } from "@/lib/utils"
import { zoomedOffset, type Zoom } from "@/traces/minimap"
import { highlightText } from "@/traces/trace-toolbar"

import { styleForSlot } from "../colors"
import { withUniqueKeys } from "../frames"
import { thresholdIcons } from "../thresholds"
import { foldLabel, moreLabel, type FoldGroup } from "./fold"
import { eventTicks, type Span } from "./trace-model"

export const rowHeight = 32
const indentStep = 12
const ErrorIcon = thresholdIcons.critical

type Bar = { offset: number; width: number }

export const spanColumns =
  "grid-cols-[min(288px,40%)_minmax(0,1fr)_76px] narrow:grid-cols-[minmax(0,1fr)_auto] narrow:grid-rows-[18px_minmax(0,1fr)]"
const nameCell = "narrow:col-start-1 narrow:row-start-1"
const barCell = "narrow:col-span-2 narrow:col-start-1 narrow:row-start-2"
const durationCell = "narrow:col-start-2 narrow:row-start-1"

function ServiceAndName({
  service,
  name,
  matched,
  needle,
}: {
  service: string
  name: string
  matched: boolean | null
  needle: string
}) {
  const highlight = matched && needle !== ""
  return (
    <>
      {service ? (
        <span className="text-muted-foreground">
          {highlight ? highlightText(service, needle) : service}{" "}
        </span>
      ) : null}
      <span
        className={
          matched === false ? "text-muted-foreground" : "text-foreground"
        }
      >
        {highlight ? highlightText(name, needle) : name}
      </span>
    </>
  )
}

function SpanBar({
  span,
  zoom,
  matched,
  onPath,
}: {
  span: Span
  zoom: Zoom
  matched: boolean | null
  onPath: boolean | null
}) {
  const bar = zoomedOffset(span, zoom)
  if (!bar) return null
  return (
    <div
      aria-hidden="true"
      className={cn(
        "absolute top-[10px] h-3 rounded-[2px] narrow:top-0 narrow:h-2",
        span.error && "bg-status-critical",
        matched === false && "opacity-30",
        onPath && "outline outline-2 -outline-offset-2 outline-foreground"
      )}
      style={{
        left: `${bar.offset * 100}%`,
        width: `${bar.width * 100}%`,
        minWidth: 2,
        backgroundColor: span.error ? undefined : styleForSlot(span.slot).color,
      }}
    />
  )
}

export function SpanRow({
  span,
  collapsed,
  open,
  matched,
  needle,
  onPath,
  dim,
  zoom,
  trace,
  detailsId,
  formatDuration,
  onToggle,
  onOpen,
}: {
  span: Span
  collapsed: boolean
  open: boolean
  matched: boolean | null
  needle: string
  onPath: boolean | null
  dim: boolean
  zoom: Zoom
  trace: { start: number; duration: number }
  detailsId: string
  formatDuration: (ms: number) => string
  onToggle: () => void
  onOpen: () => void
}) {
  const CollapseIcon = collapsed ? ChevronRightIcon : ChevronDownIcon
  const label = span.operation || span.id
  const ticks = eventTicks(span.events, trace, zoom)
  return (
    <div
      className={cn(
        "grid items-center text-xs",
        spanColumns,
        open && "bg-selection",
        (dim || onPath === false) && "opacity-[.42]"
      )}
      style={{ height: rowHeight - 1 }}
    >
      <div
        className={cn("flex min-w-0 items-center gap-1 pr-2", nameCell)}
        style={{ paddingLeft: 8 + span.depth * indentStep }}
      >
        {span.hasChildren ? (
          <button
            type="button"
            tabIndex={-1}
            aria-expanded={!collapsed}
            aria-label={`${collapsed ? "Expand" : "Collapse"} ${label}`}
            onClick={onToggle}
            className="flex size-5 shrink-0 items-center justify-center rounded-control text-muted-foreground outline-none hover:bg-selection focus-visible:ring-2 focus-visible:ring-ring"
          >
            <CollapseIcon className="size-3" aria-hidden="true" />
          </button>
        ) : (
          <span className="size-5 shrink-0" aria-hidden="true" />
        )}
        <button
          type="button"
          tabIndex={-1}
          aria-expanded={open}
          aria-controls={open ? detailsId : undefined}
          onClick={onOpen}
          className="flex min-w-0 flex-1 items-center gap-2 rounded-control text-left outline-none focus-visible:ring-2 focus-visible:ring-ring"
        >
          <span
            title={span.service ? `${span.service} ${label}` : label}
            className="min-w-0 flex-1 truncate"
          >
            <ServiceAndName
              service={span.service}
              name={label}
              matched={matched}
              needle={needle}
            />
            {matched ? (
              <span className="sr-only"> Matches the filters</span>
            ) : null}
          </span>
          {span.error ? (
            <span className="flex shrink-0 items-center gap-1 text-foreground">
              <ErrorIcon
                className="size-3 text-status-critical"
                aria-hidden="true"
              />
              Error
            </span>
          ) : null}
        </button>
      </div>
      <div className={cn("h-full min-w-0 px-2", barCell)} onClick={onOpen}>
        <div className="relative h-full">
          <SpanBar span={span} zoom={zoom} matched={matched} onPath={onPath} />
          {withUniqueKeys(ticks, String).map(({ key, item: at }) => (
            <span
              key={key}
              aria-hidden="true"
              className="absolute top-[13px] size-1.5 -translate-x-1/2 rounded-full bg-foreground narrow:top-px"
              style={{ left: `${at * 100}%` }}
            />
          ))}
        </div>
      </div>
      <div
        className={cn(
          "pr-2 text-right whitespace-nowrap text-muted-foreground tabular-nums",
          durationCell
        )}
        onClick={onOpen}
      >
        {formatDuration(span.duration)}
      </div>
    </div>
  )
}

const foldHatch =
  "bg-[repeating-linear-gradient(45deg,var(--fold-color)_0_3px,transparent_3px_6px)]"

function foldStyle(
  bar: Bar,
  color: string
): CSSProperties & Record<"--fold-color", string> {
  return {
    left: `${bar.offset * 100}%`,
    width: `${bar.width * 100}%`,
    minWidth: 2,
    "--fold-color": color,
  }
}

function FoldBar({
  group,
  bar,
  label,
  matched,
  onPath,
}: {
  group: FoldGroup
  bar: Bar
  label: string
  matched: boolean | null
  onPath: boolean | null
}) {
  return (
    <>
      <div
        aria-hidden="true"
        className={cn(
          "absolute top-[10px] h-3 rounded-[2px] narrow:top-0 narrow:h-2",
          foldHatch,
          matched === false && "opacity-30",
          onPath && "outline outline-2 -outline-offset-2 outline-foreground"
        )}
        style={foldStyle(bar, styleForSlot(group.slot).color)}
      >
        {group.errors > 0 ? (
          <span className="absolute inset-y-0 left-0 w-0.5 rounded-l-[2px] bg-status-critical" />
        ) : null}
      </div>
      <span
        aria-hidden="true"
        className="absolute top-[7px] max-w-full truncate rounded-[2px] bg-background/80 px-1 leading-4 text-muted-foreground tabular-nums narrow:hidden"
        style={{
          left: `min(${bar.offset * 100}%, calc(100% - 12rem))`,
        }}
      >
        {label}
      </span>
    </>
  )
}

export function FoldRow({
  group,
  open,
  matched,
  needle,
  onPath,
  dim,
  zoom,
  formatDuration,
  onToggle,
}: {
  group: FoldGroup
  open: boolean
  matched: boolean | null
  needle: string
  onPath: boolean | null
  dim: boolean
  zoom: Zoom
  formatDuration: (ms: number) => string
  onToggle: () => void
}) {
  const Icon = open ? ChevronDownIcon : ChevronRightIcon
  const bar = zoomedOffset(group, zoom)
  const label = foldLabel(group, formatDuration)
  const count = group.count.toLocaleString("en")
  return (
    <div
      className={cn(
        "grid items-center text-xs",
        spanColumns,
        (dim || onPath === false) && "opacity-[.42]"
      )}
      style={{ height: rowHeight - 1 }}
    >
      <div
        className={cn("flex min-w-0 items-center gap-1 pr-2", nameCell)}
        style={{ paddingLeft: 8 + group.depth * indentStep }}
      >
        <button
          type="button"
          tabIndex={-1}
          aria-expanded={open}
          aria-label={`${open ? "Close" : "Open"} the ${count} folded ${group.operation} spans, slowest first`}
          onClick={onToggle}
          className="flex size-5 shrink-0 items-center justify-center rounded-control text-muted-foreground outline-none hover:bg-selection focus-visible:ring-2 focus-visible:ring-ring"
        >
          <Icon className="size-3" aria-hidden="true" />
        </button>
        <button
          type="button"
          tabIndex={-1}
          onClick={onToggle}
          className="min-w-0 flex-1 truncate rounded-control text-left outline-none focus-visible:ring-2 focus-visible:ring-ring"
        >
          <ServiceAndName
            service={group.service}
            name={group.operation}
            matched={matched}
            needle={needle}
          />
          <span className="text-muted-foreground"> x {count} folded</span>
        </button>
      </div>
      <div className={cn("h-full min-w-0 px-2", barCell)} onClick={onToggle}>
        <div className="relative h-full">
          {bar ? (
            <FoldBar
              group={group}
              bar={bar}
              label={label}
              matched={matched}
              onPath={onPath}
            />
          ) : null}
        </div>
      </div>
      <div
        className={cn(
          "hidden pr-2 text-right whitespace-nowrap text-muted-foreground tabular-nums narrow:block",
          durationCell
        )}
        onClick={onToggle}
      >
        {bar ? label : null}
      </div>
    </div>
  )
}

export function MoreRow({
  group,
  shown,
  onMore,
}: {
  group: FoldGroup
  shown: number
  onMore: () => void
}) {
  return (
    <div
      className={cn(
        "grid items-center text-xs narrow:grid-rows-1",
        spanColumns
      )}
      style={{ height: rowHeight - 1 }}
    >
      <div
        className="flex min-w-0 items-center"
        style={{ paddingLeft: 8 + group.depth * indentStep + 20 }}
      >
        <Button
          type="button"
          variant="ghost"
          size="xs"
          tabIndex={-1}
          onClick={onMore}
        >
          {moreLabel(group, shown)}
        </Button>
      </div>
      <div className="h-full narrow:hidden" />
    </div>
  )
}
