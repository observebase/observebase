import {
  useLayoutEffect,
  useMemo,
  useRef,
  type ComponentProps,
  type CSSProperties,
} from "react"

import { anchorProps, NewTabMark } from "@/dashboards/dashboard-links"
import { cn } from "@/lib/utils"

import {
  useStableActionRunner,
  type StableActionRunner,
} from "../actions/action-runner"
import { itemInteraction } from "../actions/item-interaction"
import { LinksMenu } from "../actions/links-menu"
import type { FieldResolver, LinkScope } from "../field-config"
import { thresholdIcons } from "../thresholds"
import type { PanelRenderer } from "../types"
import { useAnchorPublisher } from "../anchor-layout"
import { valueAnchorLayout } from "../value-layout"
import {
  gaugeLimits,
  gaugeModel,
  gaugeScope,
  gaugeSizes,
  labelPosition,
  valueFontSize,
  type Gauge,
  type GaugeSizes,
} from "./gauge-model"
import { gaugeGrid, gridGap } from "./gauge-grid"
import { GaugeSvg } from "./gauge-svg"

const bodyInsetX = 16
const bodyInsetY = 8
const compactCellWidth = 160

type CellProps = {
  gauge: Gauge
  named: boolean
  compact: boolean
  sizes: GaugeSizes
  fields: FieldResolver
  scope: Omit<
    LinkScope,
    "row" | "seriesName" | "fieldName" | "value" | "valueText"
  >
  runner: StableActionRunner
}

const nameOffset = 17
const wordOffset = 29

function offsetRow(offset: number): CSSProperties {
  return { top: `calc(50% + ${offset}cqmin)`, transform: "translateY(-50%)" }
}

function GaugeValue({
  gauge,
  compact,
  size,
  links,
  actions,
  onAction,
  reason,
}: {
  gauge: Gauge
  compact: boolean
  size: GaugeSizes["valueSize"]
} & Pick<
  ComponentProps<typeof LinksMenu>,
  "links" | "actions" | "onAction" | "reason"
>) {
  const [first, ...more] = links
  const hasMenu = more.length > 0 || actions.length > 0
  const shown = compact ? gauge.compact : gauge.text
  return (
    <div
      className="absolute inset-x-0 flex items-center justify-center gap-1"
      style={offsetRow(0)}
    >
      <span
        data-gauge-value=""
        title={shown === gauge.text ? undefined : gauge.text}
        className="leading-none font-semibold text-foreground tabular-nums"
        style={{
          fontSize: size
            ? `${size}px`
            : `${valueFontSize(shown, hasMenu).toFixed(2)}cqmin`,
        }}
      >
        {first ? (
          <a
            {...anchorProps(first)}
            title={first.title || undefined}
            aria-label={`${gauge.text}: ${first.title}${first.newTab ? " (opens in new tab)" : ""}`}
            className="inline-flex items-center gap-1 underline decoration-border underline-offset-4 hover:decoration-current"
          >
            {shown}
            {first.newTab ? <NewTabMark /> : null}
          </a>
        ) : (
          shown
        )}
      </span>
      {hasMenu ? (
        <LinksMenu
          links={more}
          actions={actions}
          onAction={onAction}
          reason={reason}
        />
      ) : null}
    </div>
  )
}

function GaugeName({
  name,
  size,
}: {
  name: string
  size: GaugeSizes["titleSize"]
}) {
  return (
    <div
      className="absolute inset-x-0 flex justify-center"
      style={offsetRow(nameOffset)}
    >
      <span
        title={name}
        className="max-w-[70cqmin] truncate leading-none text-muted-foreground"
        style={{
          fontSize: size ? `${size}px` : "clamp(11px, 7cqmin, 16px)",
        }}
      >
        {name}
      </span>
    </div>
  )
}

function GaugeWord({
  threshold: { level, label, color },
  offset,
}: {
  threshold: Gauge["threshold"]
  offset: number
}) {
  if (level === "base") return null
  const Icon = thresholdIcons[level]
  return (
    <div
      className="absolute inset-x-0 flex items-center justify-center gap-1 leading-none font-medium text-foreground"
      style={{
        ...offsetRow(offset),
        fontSize: "clamp(11px, 6.5cqmin, 14px)",
      }}
    >
      <Icon
        aria-hidden="true"
        data-gauge-icon=""
        style={{
          color: color ?? undefined,
          width: "1.2em",
          height: "1.2em",
        }}
      />
      {label}
    </div>
  )
}

function GaugeCell({
  gauge,
  named,
  compact,
  sizes,
  fields,
  scope,
  runner,
}: CellProps) {
  const { links, actions, oneClick, run } = itemInteraction(
    gauge,
    gaugeScope(gauge, fields, scope),
    runner
  )
  const linked = links.length > 0
  const { level, label: word } = gauge.threshold
  const value = (
    <GaugeValue
      gauge={gauge}
      compact={compact}
      size={sizes.valueSize}
      links={links}
      actions={actions}
      onAction={run}
      reason={runner.reason}
    />
  )
  return (
    <div
      data-gauge-cell=""
      data-value-key={gauge.key}
      {...oneClick}
      className="[container-type:size] relative min-h-0 min-w-0 data-one-click:cursor-pointer"
    >
      <div
        role="meter"
        aria-label={gauge.name}
        aria-valuemin={gauge.min}
        aria-valuemax={gauge.max}
        aria-valuenow={gauge.meterValue}
        aria-valuetext={word ? `${gauge.text}, ${word}` : gauge.text}
        data-gauge={gauge.name}
        data-markers={gauge.markers.length > 0}
        data-threshold={level}
        className="absolute inset-0"
      >
        <GaugeSvg gauge={gauge} />
        {gauge.labels.map((label) => {
          const { x, y } = labelPosition(label.fraction)
          return (
            <span
              key={`${label.fraction}:${label.text}`}
              data-threshold-label=""
              className="absolute leading-none text-muted-foreground tabular-nums @max-[120px]:hidden"
              style={{
                left: `${x}%`,
                top: `${y}%`,
                transform: "translate(-50%, -50%)",
                fontSize: "clamp(9px, 5cqmin, 12px)",
              }}
            >
              {label.text}
            </span>
          )
        })}
        {linked ? null : value}
        {named ? <GaugeName name={gauge.name} size={sizes.titleSize} /> : null}
        <GaugeWord
          threshold={gauge.threshold}
          offset={named ? wordOffset : nameOffset}
        />
      </div>
      {linked ? value : null}
    </div>
  )
}

const GaugePanel: PanelRenderer = ({
  panel,
  frames,
  fields,
  display,
  zone,
  meta,
  links,
  width,
  height,
}) => {
  const { runner, dialog } = useStableActionRunner(panel.id, meta)
  const gauges = useMemo(
    () => gaugeModel(frames, fields, display, zone),
    [frames, fields, display, zone]
  )
  const limits = gaugeLimits(display)
  const sizes = gaugeSizes(display)
  const { columns, rows } = gaugeGrid(
    gauges.length,
    width - bodyInsetX,
    height - bodyInsetY,
    limits
  )
  const limited =
    limits.minWidth !== undefined || limits.minHeight !== undefined
  const gridRef = useRef<HTMLDivElement>(null)
  const publish = useAnchorPublisher("gauge")
  useLayoutEffect(() => {
    const grid = gridRef.current
    if (grid === null) return
    const measure = () =>
      publish(
        valueAnchorLayout(
          grid,
          gauges.map(({ key, name, frame, text }) => ({
            key,
            name,
            labels: frame.labels,
            text,
          })),
          { width, height }
        )
      )
    measure()
    grid.addEventListener("scroll", measure, { passive: true })
    return () => grid.removeEventListener("scroll", measure)
  }, [publish, gauges, width, height])
  const cellWidth = Math.max(
    limits.minWidth ?? 0,
    (width - bodyInsetX - gridGap * (columns - 1)) / columns
  )

  return (
    <>
      <div
        ref={gridRef}
        data-gauge-grid
        className={cn(
          "grid p-2 pt-0",
          limited ? "overflow-auto" : "overflow-hidden"
        )}
        style={{
          width,
          height,
          gap: gridGap,
          gridTemplateColumns: `repeat(${columns}, minmax(${limits.minWidth ?? 0}px, 1fr))`,
          gridTemplateRows: `repeat(${rows}, minmax(${limits.minHeight ?? 0}px, 1fr))`,
        }}
      >
        {gauges.map((gauge) => (
          <GaugeCell
            key={gauge.key}
            gauge={gauge}
            named={gauges.length > 1}
            compact={cellWidth < compactCellWidth}
            sizes={sizes}
            fields={fields}
            scope={links}
            runner={runner}
          />
        ))}
      </div>
      {dialog}
    </>
  )
}

export default GaugePanel
