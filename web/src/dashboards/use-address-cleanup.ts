import { useEffect } from "react"

import { useSetDashboardSearch, type DashboardSearch } from "./search"

export function useDropMissingPanels({
  view,
  inspect,
}: {
  view: boolean
  inspect: boolean
}) {
  const setSearch = useSetDashboardSearch()
  useEffect(() => {
    if (!view && !inspect) return
    setSearch(
      (state) => ({
        ...state,
        viewPanel: view ? undefined : state.viewPanel,
        inspect: inspect ? undefined : state.inspect,
        inspectTab: inspect ? undefined : state.inspectTab,
      }),
      { replace: true }
    )
  }, [view, inspect, setSearch])
}

export function useClosePanesForLayout(
  search: DashboardSearch,
  editing: boolean
) {
  const setSearch = useSetDashboardSearch()
  const paneInAddress =
    editing &&
    (search.panel !== undefined ||
      search.edit !== undefined ||
      search.share === true ||
      search.viewPanel !== undefined ||
      search.inspect !== undefined)
  useEffect(() => {
    if (!paneInAddress) return
    setSearch(
      (state) => ({
        ...state,
        panel: undefined,
        edit: undefined,
        share: false,
        viewPanel: undefined,
        inspect: undefined,
        inspectTab: undefined,
      }),
      { replace: true }
    )
  }, [paneInAddress, setSearch])
}
