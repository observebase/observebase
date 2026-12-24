import { create } from "zustand"

type LiveDashboardStreams = {
  liveSince: Record<string, number>
  setLive: (dashboardId: string, live: boolean) => void
}

export const useLiveDashboardStreams = create<LiveDashboardStreams>()(
  (set) => ({
    liveSince: {},
    setLive: (dashboardId, live) =>
      set((state) => {
        if ((state.liveSince[dashboardId] !== undefined) === live) return state
        const liveSince = { ...state.liveSince }
        if (live) liveSince[dashboardId] = Date.now()
        else Reflect.deleteProperty(liveSince, dashboardId)
        return { liveSince }
      }),
  })
)

export function useDashboardLiveSince(dashboardId: string): number | undefined {
  return useLiveDashboardStreams((state) => state.liveSince[dashboardId])
}
