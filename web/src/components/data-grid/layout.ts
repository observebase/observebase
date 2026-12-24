const virtualiseAbove = 100
const minGridHeight = 384
const minViewportShare = 0.6
const pageBottomGap = 48
export const pagerHeight = 52
export const statusMinWidth = 160
const actionFallbackWidth = 120

export type GridLayout = "autoHeight" | "normal"

export function gridLayout(rowCount: number): GridLayout {
  return rowCount > virtualiseAbove ? "normal" : "autoHeight"
}

export function fillHeight(
  visibleHeight: number,
  top: number,
  footerHeight = 0
): number {
  return Math.max(
    minGridHeight,
    Math.floor(visibleHeight * minViewportShare),
    Math.floor(visibleHeight - Math.max(0, top) - pageBottomGap - footerHeight)
  )
}

type SizedColumn = {
  width?: number | undefined
  minWidth?: number | undefined
  flex?: number | undefined
  status?: boolean | undefined
  action?: boolean | undefined
}

export type ColumnSizing = {
  width?: number
  minWidth?: number
  flex?: number
  pinned?: "right"
}

export function columnSizing(column: SizedColumn): ColumnSizing {
  if (column.action === true) {
    const width = column.width ?? column.minWidth ?? actionFallbackWidth
    return { width, minWidth: width, pinned: "right" }
  }
  const floor =
    column.status === true
      ? Math.max(column.minWidth ?? 0, statusMinWidth)
      : column.minWidth
  if (column.width !== undefined) {
    return {
      width: floor === undefined ? column.width : Math.max(column.width, floor),
      ...(floor === undefined ? {} : { minWidth: floor }),
    }
  }
  return {
    flex: column.flex ?? 1,
    ...(floor === undefined ? {} : { minWidth: floor }),
  }
}
