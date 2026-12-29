import type {
  ICellRendererParams,
  IsFullWidthRowParams,
  RowHeightParams,
} from "ag-grid-community"
import { useMemo } from "react"

import { DetailRow, detailRowEstimate } from "./detail-row"
import type { GridLine } from "./lines"
import { NarrowRow, narrowRowEstimate, type FullWidthRows } from "./narrow-row"

export function FullWidthRow<T>(params: ICellRendererParams<GridLine<T>>) {
  return params.data?.detail === true ? (
    <DetailRow {...params} />
  ) : (
    <NarrowRow {...params} />
  )
}

function narrowHeight<T>({ data }: RowHeightParams<GridLine<T>>) {
  return data?.detail === true ? detailRowEstimate : narrowRowEstimate
}

function everyRowFullWidth() {
  return true
}

export function useFullWidthRows<T>(
  narrow: boolean,
  hasDetail: boolean,
  fullWidthRow: FullWidthRows<T> | undefined
) {
  const isFullWidthRow = useMemo(
    () =>
      narrow
        ? everyRowFullWidth
        : hasDetail || fullWidthRow !== undefined
          ? ({ rowNode }: IsFullWidthRowParams<GridLine<T>>) =>
              rowNode.data !== undefined &&
              (rowNode.data.detail ||
                fullWidthRow?.is(rowNode.data.row) === true)
          : undefined,
    [narrow, hasDetail, fullWidthRow]
  )
  const getRowHeight = useMemo(
    () =>
      narrow
        ? narrowHeight
        : hasDetail || fullWidthRow !== undefined
          ? ({ data }: RowHeightParams<GridLine<T>>) =>
              data?.detail === true
                ? detailRowEstimate
                : data !== undefined && fullWidthRow?.is(data.row)
                  ? narrowRowEstimate
                  : undefined
          : undefined,
    [narrow, hasDetail, fullWidthRow]
  )
  return {
    ...(isFullWidthRow === undefined ? {} : { isFullWidthRow }),
    ...(getRowHeight === undefined ? {} : { getRowHeight }),
  }
}
