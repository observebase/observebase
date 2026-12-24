import type { GridApi } from "ag-grid-community"

type FitApi = Pick<GridApi, "autoSizeColumns" | "isDestroyed">

export function fitColumnsToContent(api: FitApi, available: number) {
  if (api.isDestroyed() || available <= 0) return
  api.autoSizeColumns({ scaleUpToFitGridWidth: true })
}
