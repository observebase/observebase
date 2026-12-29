import type { ReactNode } from "react"

import { useTheme } from "@/lib/theme"
import { cn } from "@/lib/utils"

import { oneClickTarget, type FieldAction } from "../actions/field-actions"
import {
  runFieldAction,
  type StableActionRunner,
} from "../actions/action-runner"
import { resolveColor } from "../colors"
import { cssColorToRgb } from "../contrast"
import type { FieldResolver, LinkScope, ResolvedLink } from "../field-config"
import { oneClickProps } from "@/dashboards/dashboard-links"
import { ActionsCell } from "./cells/actions"
import { fillTextColor, type CellSpec } from "./cells/cell-model"
import { GaugeCell } from "./cells/gauge"
import { ImageCell } from "./cells/image"
import { JsonCell } from "./cells/json"
import { LinksCell } from "./cells/links"
import { MarkdownCell } from "./cells/markdown"
import { PillCell } from "./cells/pill"
import { SparklineCell } from "./cells/sparkline"
import { TextCell } from "./cells/text"
import { CellTooltip } from "./cell-tooltip"
import { InspectCell } from "./inspect-cell"
import { rowSizing, tooltipSideOf, type RowHeight } from "./table-layout"
import {
  cellActions,
  cellLinks,
  cellOf,
  cellScope,
  cellSpecAt,
  cellTooltipAt,
  gaugeFractionAt,
  sparklineAt,
  type Cell,
  type TableColumn,
  type TableRow as ModelRow,
} from "./table-model"

import {
  alignClasses,
  justifyClasses,
  cellFill,
  type ColumnView,
} from "./column-view"
const bodyPadding: Record<RowHeight, string> = {
  sm: "py-1",
  md: "py-2",
  lg: "py-3",
}

function useFillText(fill: string | null): string | undefined {
  useTheme()
  return fillTextColor(fill, (value) => cssColorToRgb(resolveColor(value)))
}

type CellProps = {
  row: ModelRow
  fields: FieldResolver
  scope: LinkScope
}

function CellContent({
  column,
  row,
  fields,
  links,
  actions,
  onAction,
  reason,
  spec,
  cell,
  filled,
  grows,
}: Pick<CellProps, "row" | "fields"> & {
  column: TableColumn
  links: ResolvedLink[]
  actions: FieldAction[]
  onAction: (action: FieldAction) => void
  reason: string | null
  spec: CellSpec
  cell: Cell
  filled: boolean
  grows: boolean
}) {
  const value = row.values[column.key]
  switch (spec.type) {
    case "gauge":
      return (
        <GaugeCell
          cell={cell}
          spec={spec}
          gauge={gaugeFractionAt(fields, column, row)}
        />
      )
    case "sparkline": {
      const spark = sparklineAt(fields, column, row)
      if (spark) {
        return <SparklineCell cell={cell} spec={spec} {...spark} />
      }
      break
    }
    case "json":
      return <JsonCell value={value} text={cell.text} />
    case "image":
      return (
        <ImageCell
          value={value}
          alt={spec.imageAlt ?? column.label}
          title={spec.imageTitle}
        />
      )
    case "links":
      return <LinksCell cell={cell} links={links} />
    case "pill":
      return <PillCell value={value} />
    case "markdown":
      return <MarkdownCell value={value} grows={grows} />
    case "actions":
      return <ActionsCell cell={cell} actions={actions} onAction={onAction} />
  }
  return (
    <TextCell
      cell={cell}
      links={links}
      actions={actions}
      onAction={onAction}
      reason={reason}
      tinted={!filled && spec.type !== "background"}
    />
  )
}

function oneClickOf(
  spec: CellSpec,
  links: ResolvedLink[],
  actions: FieldAction[],
  runner: StableActionRunner,
  runAction: (action: FieldAction) => void
) {
  if (spec.type === "links" || spec.type === "actions") return {}
  const target = oneClickTarget(links, actions)
  if (target === null) return {}
  if (target.kind === "link") return oneClickProps(links)
  return runner.reason === null
    ? oneClickProps(links, () => runAction(target.action))
    : {}
}

function HeightLimit({
  px,
  children,
}: {
  px: number | null
  children: ReactNode
}) {
  if (px === null) return children
  return (
    <div className="overflow-hidden" style={{ maxHeight: px }}>
      {children}
    </div>
  )
}

export function BodyCell({
  view,
  views,
  row,
  fields,
  scope,
  display,
  autoHeight,
  runner,
}: CellProps & {
  view: ColumnView
  views: readonly ColumnView[]
  display: Record<string, unknown>
  autoHeight: boolean
  runner: StableActionRunner
}) {
  const { column } = view
  const value = row.values[column.key]
  const cell = cellOf(fields, column, row)
  const spec = cellSpecAt(fields, column, row)
  const sizing = rowSizing(display, spec.dynamicHeight)
  const tooltip = cellTooltipAt(fields, column, row)
  const fill = cellFill(fields, views, column, row)
  const filled = fill !== null
  const fillText = useFillText(fill)
  const links = cellLinks(fields, column, row, cell, scope)
  const actions = cellActions(fields, column, row, cell, scope)
  function runAction(action: FieldAction) {
    runFieldAction(runner, action, cellScope(fields, column, row, cell, scope))
  }
  const oneClick = oneClickOf(spec, links, actions, runner, runAction)
  const content = (
    <CellContent
      column={column}
      row={row}
      fields={fields}
      links={links}
      actions={actions}
      onAction={runAction}
      reason={runner.reason}
      spec={spec}
      cell={cell}
      filled={filled}
      grows={sizing.grows}
    />
  )
  const inner = view.inspect ? (
    <span className={cn("flex items-center gap-1", justifyClasses[view.align])}>
      {content}
      <InspectCell label={column.label} value={value} text={cell.text} />
    </span>
  ) : (
    content
  )
  const wraps = spec.wrap || sizing.grows
  return (
    <div
      data-column={column.label}
      data-cell={spec.type}
      {...oneClick}
      data-threshold={cell.level ?? undefined}
      title={cell.word || undefined}
      style={fillText === undefined ? undefined : { color: fillText }}
      className={cn(
        "flex w-full min-w-0 items-center px-2 data-one-click:cursor-pointer",
        autoHeight ? bodyPadding[sizing.padding] : "h-full",
        justifyClasses[view.align],
        alignClasses[view.align],
        column.type === "number" && "tabular-nums",
        value === null && !filled && "text-muted-foreground"
      )}
    >
      <div
        className={cn(
          "min-w-0",
          wraps
            ? "break-words whitespace-normal"
            : "overflow-hidden text-ellipsis whitespace-nowrap"
        )}
      >
        <CellTooltip
          text={tooltip?.text ?? null}
          side={tooltipSideOf(tooltip?.placement ?? "auto")}
        >
          <HeightLimit px={sizing.maxHeight}>{inner}</HeightLimit>
        </CellTooltip>
      </div>
    </div>
  )
}
