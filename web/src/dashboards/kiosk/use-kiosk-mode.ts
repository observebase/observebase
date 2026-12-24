import type { RefObject } from "react"

import { useSetDashboardSearch, type DashboardSearch } from "../search"
import { useKiosk } from "./use-kiosk"
import { requestFullscreen, useKioskFullscreen } from "./use-kiosk-fullscreen"

type Args = {
  dashboardId: string
  folderId: string
  search: DashboardSearch
  grid: RefObject<HTMLElement | null>
}

function withoutKiosk(state: DashboardSearch): DashboardSearch {
  return { ...state, kiosk: undefined, cycle: undefined, interval: undefined }
}

export function useKioskMode(args: Args) {
  const setSearch = useSetDashboardSearch()
  useKiosk(args)
  const { offerFullscreen, leave } = useKioskFullscreen(
    args.search.kiosk === true,
    () => setSearch(withoutKiosk)
  )
  const enter = (cycle?: "folder") => {
    requestFullscreen()
    setSearch((state) => ({
      ...state,
      kiosk: true,
      ...(cycle === undefined ? {} : { cycle }),
    }))
  }
  return { offerFullscreen, enter, leave }
}
