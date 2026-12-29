import type { ReactNode } from "react"

import type { Zoom } from "@/traces/minimap"

import {
  foldLabel,
  foldPage,
  moreLabel,
  rowId,
  type FoldGroup,
  type Row,
} from "./fold"
import type { Span } from "./trace-model"
import { FoldRow, MoreRow, SpanRow } from "./trace-rows"
import type { TraceViewProps } from "./traces-panel"
import type { TraceState } from "./use-trace-state"

const itemClass =
  "scroll-mt-[25px] border-b border-border outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset"

type Highlighting = {
  matchedIds: ReadonlySet<string> | null
  needle: string
  criticalPathIds: ReadonlySet<string> | undefined
  dimmed: ReadonlySet<string> | undefined
}

type ItemProps = {
  model: TraceViewProps["model"]
  state: TraceState
  highlighting: Highlighting
  zoom: Zoom
  tabStop: boolean
}

function someIn(
  ids: ReadonlySet<string> | undefined | null,
  spans: readonly { id: string }[]
): boolean | null {
  return ids ? spans.some((span) => ids.has(span.id)) : null
}

function everyIn(
  ids: ReadonlySet<string> | undefined | null,
  spans: readonly { id: string }[]
): boolean {
  return ids ? spans.every((span) => ids.has(span.id)) : false
}

function FoldItem({
  group,
  model,
  state,
  highlighting,
  zoom,
  tabStop,
}: ItemProps & { group: FoldGroup }) {
  const isOpen = state.foldOpen(group)
  return (
    <li
      role="treeitem"
      data-span-id={group.id}
      aria-level={group.depth + 1}
      aria-expanded={isOpen}
      aria-selected={false}
      aria-label={`${group.operation}, ${group.count.toLocaleString("en")} folded spans, ${foldLabel(group, model.formatDuration)}`}
      tabIndex={tabStop ? 0 : -1}
      className={itemClass}
    >
      <FoldRow
        group={group}
        open={isOpen}
        matched={someIn(highlighting.matchedIds, group.spans)}
        needle={highlighting.needle}
        onPath={someIn(highlighting.criticalPathIds, group.spans)}
        dim={everyIn(highlighting.dimmed, group.spans)}
        zoom={zoom}
        formatDuration={model.formatDuration}
        onToggle={() => state.toggleFold(group)}
      />
    </li>
  )
}

function SpanItem({
  span,
  model,
  state,
  highlighting: { matchedIds, needle, criticalPathIds, dimmed },
  zoom,
  tabStop,
  detailsId,
  onOpen,
  children,
}: ItemProps & {
  span: Span
  detailsId: string
  onOpen: (id: string) => void
  children: ReactNode
}) {
  const isOpen = span.id === state.openId
  const isCollapsed = state.collapsed.has(span.id)
  return (
    <li
      role="treeitem"
      data-span-id={span.id}
      aria-level={span.depth + 1}
      aria-expanded={span.hasChildren ? !isCollapsed : undefined}
      aria-selected={isOpen}
      tabIndex={tabStop ? 0 : -1}
      className={itemClass}
    >
      <SpanRow
        span={span}
        collapsed={isCollapsed}
        open={isOpen}
        matched={matchedIds?.has(span.id) ?? null}
        needle={needle}
        onPath={criticalPathIds?.has(span.id) ?? null}
        dim={dimmed?.has(span.id) ?? false}
        zoom={zoom}
        trace={model}
        detailsId={detailsId}
        formatDuration={model.formatDuration}
        onToggle={() => state.toggle(span.id)}
        onOpen={() => onOpen(span.id)}
      />
      {isOpen ? children : null}
    </li>
  )
}

export function TraceTreeItem({
  row,
  detailsId,
  onOpen,
  children,
  ...item
}: ItemProps & {
  row: Row
  detailsId: string
  onOpen: (id: string) => void
  children: ReactNode
}) {
  switch (row.kind) {
    case "fold":
      return <FoldItem group={row.group} {...item} />
    case "more":
      return (
        <li
          role="treeitem"
          data-span-id={rowId(row)}
          aria-level={row.group.depth + 1}
          aria-selected={false}
          aria-label={`${moreLabel(row.group, row.shown)} folded ${row.group.operation} spans`}
          tabIndex={item.tabStop ? 0 : -1}
          className={itemClass}
        >
          <MoreRow
            group={row.group}
            shown={row.shown}
            onMore={() => item.state.showFold(row.group, row.shown + foldPage)}
          />
        </li>
      )
    case "span":
      return (
        <SpanItem
          span={row.span}
          detailsId={detailsId}
          onOpen={onOpen}
          {...item}
        >
          {children}
        </SpanItem>
      )
  }
}
