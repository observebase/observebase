import {
  memo,
  useCallback,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  type KeyboardEvent,
  type ReactNode,
} from "react"
import { GridLayout, useContainerWidth, type Layout } from "react-grid-layout"
import { verticalCompactor } from "react-grid-layout/core"
import "react-grid-layout/css/styles.css"

import type { Selections } from "@/api/keys"
import { fadingInClass } from "@/components/motion"
import { cn } from "@/lib/utils"
import { rendererManifests } from "@/panels"
import type { Dashboard } from "@/spec"

import { membershipOf, rowCompactor } from "./edit/layout"
import { panelDragCancel } from "./edit/panel-move-handle"
import {
  columnsFor,
  fitLayout,
  gridColumns,
  gridMargin,
  pixelWidth,
} from "./fit-layout"
import { expandLayout, type LayoutItem } from "./rows/expand-layout"
import { RowHeader } from "./rows/row-header"
import { useRowStore } from "./rows/row-store"
import {
  isSelectionKey,
  nextSelection,
  useSelectionStore,
} from "./selection-store"
import {
  gridRowHeight,
  pixelHeight,
  rowsFor,
  stackedColumns,
  stackedHeight,
} from "./stack-heights"

const singleColumnBelow = 768
const resizeHandles = ["e", "s", "se"] as const
const gridConfig = {
  cols: gridColumns,
  rowHeight: gridRowHeight,
  margin: [gridMargin, gridMargin],
  containerPadding: [0, 0],
} as const

type Size = { width: number; height: number }
export type PanelItem = Extract<LayoutItem, { kind: "panel" }>

type Props = {
  dashboardId: string
  spec: Dashboard
  selections: Selections
  values: Record<string, string[] | undefined>
  renderPanel: (item: PanelItem, size: Size) => ReactNode
  editable?: boolean | undefined
  layout?: Layout | undefined
  onLayoutChange?: ((layout: Layout) => void) | undefined
  selectedId?: string | null | undefined
  newPanelIds?: ReadonlySet<string> | undefined
}

const noRows: Record<string, boolean> = {}

function positionsOf(layout: Layout): string {
  return layout.map(({ i, x, y, w, h }) => `${i}:${x},${y},${w},${h}`).join("|")
}

function useNewPositionsThisCommit(layout: Layout) {
  const positions = positionsOf(layout)
  const committed = useRef(positions)
  const changed = useRef(false)
  useLayoutEffect(() => {
    changed.current = committed.current !== positions
    committed.current = positions
  })
  useEffect(() => {
    changed.current = false
  })
  return changed
}

function viewItem(entry: LayoutItem): Layout[number] {
  const { x, y, w, h } = entry.gridPos
  return { i: entry.key, x, y, w, h }
}

export const DashboardGrid = memo(function DashboardGrid({
  dashboardId,
  spec,
  selections,
  values,
  renderPanel,
  editable = false,
  layout,
  onLayoutChange,
  selectedId = null,
  newPanelIds,
}: Props) {
  const { width, mounted, containerRef, measureWidth } = useContainerWidth({
    measureBeforeMount: true,
  })
  const collapsed = useRowStore((state) => state.collapsed[dashboardId])
  const toggleRow = useRowStore((state) => state.toggle)
  const editing = layout !== undefined
  useLayoutEffect(() => {
    measureWidth()
  }, [measureWidth, editing])

  const ordered = useMemo(() => {
    const byId = new Map((layout ?? []).map((item) => [item.i, item]))
    return expandLayout({
      spec,
      collapsed: collapsed ?? noRows,
      selections,
      values: (name) => values[name],
      editing,
    })
      .flatMap((entry) => {
        const item = editing ? byId.get(entry.key) : viewItem(entry)
        return item ? [{ entry, item }] : []
      })
      .sort((a, b) => a.item.y - b.item.y || a.item.x - b.item.x)
  }, [spec, layout, collapsed, selections, values, editing])

  const compactor = useMemo(
    () => (editing ? rowCompactor(membershipOf(spec)) : verticalCompactor),
    [editing, spec]
  )

  const stacked = width < singleColumnBelow
  const gridItems = useMemo(() => {
    const items = ordered.map(({ entry, item }) =>
      stacked && entry.kind === "panel"
        ? {
            ...item,
            h: rowsFor(
              stackedHeight(
                item.h,
                rendererManifests.get(entry.panel.type)?.minHeight
              )
            ),
          }
        : item
    )
    if (editing && !stacked) {
      return editable
        ? items.map((item) =>
            item.static || item.i === selectedId
              ? item
              : { ...item, isDraggable: false, isResizable: false }
          )
        : items
    }
    const minimum = new Map(
      ordered.map(({ entry, item }) => [
        item.i,
        stacked
          ? stackedColumns(
              entry.kind === "panel" ? entry.panel.type : undefined
            )
          : columnsFor(
              entry.kind === "panel"
                ? rendererManifests.get(entry.panel.type)?.minWidth
                : undefined,
              width
            ),
      ])
    )
    const fixed = new Set(
      stacked
        ? []
        : ordered.flatMap(({ entry, item }) =>
            entry.kind === "panel" && entry.panel.responsive === false
              ? [item.i]
              : []
          )
    )
    return fitLayout(items, minimum, fixed)
  }, [editing, editable, selectedId, stacked, ordered, width])

  const panelOrder = useMemo(
    () =>
      ordered.flatMap(({ entry }) =>
        entry.kind === "panel" && entry.first ? [entry.panel.id] : []
      ),
    [ordered]
  )

  const movable = editable && !stacked
  const dragConfig = useMemo(
    () => ({
      enabled: movable,
      handle: ".panel-drag-handle",
      cancel: panelDragCancel,
      threshold: 3,
    }),
    [movable]
  )
  const resizeConfig = useMemo(
    () => ({ enabled: movable, handles: resizeHandles }),
    [movable]
  )

  const givenNewPositions = useNewPositionsThisCommit(gridItems)
  const reportLayout = useCallback(
    (next: Layout) => {
      if (!layout || !onLayoutChange || givenNewPositions.current) return
      const given = new Map(layout.map((item) => [item.i, item]))
      onLayoutChange(
        next.map((item) => {
          const original = given.get(item.i)
          return original
            ? { ...original, x: item.x, y: item.y, w: item.w, h: item.h }
            : item
        })
      )
    },
    [layout, onLayoutChange, givenNewPositions]
  )

  function moveSelection(event: KeyboardEvent<HTMLDivElement>) {
    const title = event.target
    if (
      !(title instanceof HTMLElement) ||
      !title.hasAttribute("data-panel-title") ||
      !isSelectionKey(event.key) ||
      event.altKey ||
      event.ctrlKey ||
      event.metaKey ||
      event.shiftKey
    ) {
      return
    }
    const current =
      title.closest<HTMLElement>("[data-panel-id]")?.dataset.panelId ?? null
    const next = nextSelection(panelOrder, current, event.key)
    if (next === null) return
    event.preventDefault()
    useSelectionStore.getState().select(dashboardId, next)
    const grid = event.currentTarget
    requestAnimationFrame(() =>
      grid
        .querySelector<HTMLElement>(
          `[data-panel-id="${CSS.escape(next)}"] [data-panel-title]`
        )
        ?.focus()
    )
  }

  return (
    <div ref={containerRef} className="w-full" onKeyDown={moveSelection}>
      {mounted ? (
        <GridLayout
          width={width}
          layout={gridItems}
          compactor={compactor}
          gridConfig={gridConfig}
          dragConfig={dragConfig}
          resizeConfig={resizeConfig}
          {...(stacked ? {} : { onLayoutChange: reportLayout })}
        >
          {ordered.map(({ entry }, index) => {
            const size = gridItems[index]
            if (size === undefined)
              throw new Error(`no grid item for ${entry.key}`)
            return (
              <div
                key={entry.key}
                className={
                  entry.kind === "panel" &&
                  entry.first &&
                  entry.panel.id === selectedId
                    ? "z-10"
                    : undefined
                }
              >
                {entry.kind === "row" ? (
                  <RowHeader
                    rowId={entry.row.id}
                    title={entry.title}
                    collapsed={entry.collapsed}
                    childCount={entry.childCount}
                    onToggle={
                      editing
                        ? undefined
                        : () =>
                            toggleRow(
                              dashboardId,
                              entry.row.id,
                              entry.row.collapsed ?? false
                            )
                    }
                  />
                ) : null}
                {entry.kind === "note" ? (
                  <p className="flex size-full items-center text-xs text-muted-foreground">
                    {entry.text}
                  </p>
                ) : null}
                {entry.kind === "panel" ? (
                  <div
                    className={cn(
                      "size-full",
                      newPanelIds?.has(entry.panel.id) && fadingInClass
                    )}
                  >
                    {renderPanel(entry, {
                      width: pixelWidth(width, size.w),
                      height: pixelHeight(size.h),
                    })}
                  </div>
                ) : null}
              </div>
            )
          })}
        </GridLayout>
      ) : null}
    </div>
  )
})
