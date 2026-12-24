import type { ReactNode } from "react"
import { QueryClientProvider, useQuery } from "@tanstack/react-query"
import { act, renderHook, waitFor } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { dashboardKeys, observebaseKeys } from "@/api/keys"
import type { Dashboard } from "@/spec"
import { envelopeFixture } from "@/test/fake-server"
import { testQueryClient } from "@/test/render"
import { created, fakeApi } from "@/test/signed-in"

import {
  latestDashboardQuery,
  usePatchPanels,
  useRestoreVersion,
  type DashboardEnvelope,
} from "./queries"

const spec: Dashboard = {
  specVersion: "0",
  title: "Checkout",
  time: { from: "now-1h", to: "now" },
  panels: [],
}

const draft = {
  run_id: "r1",
  saves: 2,
  base_version: 3,
  summary: "Notes say more",
  panels_changed: ["t1"],
  can_save: "version" as const,
}

function heldDraft() {
  const queryClient = testQueryClient()
  queryClient.setQueryData<DashboardEnvelope>(dashboardKeys.latest("dash1"), {
    ...envelopeFixture(spec, { version: 3 }),
    draft,
  })
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  )
  return { queryClient, wrapper }
}

function savedVersion4() {
  return created({
    ...envelopeFixture(spec, { version: 4 }),
    outcome: "created",
  })
}

function cached(queryClient: ReturnType<typeof testQueryClient>) {
  return queryClient.getQueryData<DashboardEnvelope>(
    dashboardKeys.latest("dash1")
  )
}

describe("storing a saved version", () => {
  it("keeps a newer version that arrived before the save's answer", async () => {
    fakeApi({ "POST /dashboards/dash1/panels": savedVersion4() })
    const { queryClient, wrapper } = heldDraft()
    const { result } = renderHook(() => usePatchPanels("dash1"), { wrapper })
    queryClient.setQueryData(
      dashboardKeys.latest("dash1"),
      envelopeFixture(spec, { version: 5 })
    )

    await act(() =>
      result.current.mutateAsync({
        patch: { delete: ["t9"] },
        summary: "Remove a panel",
        parent_version: 3,
      })
    )

    expect(cached(queryClient)?.version.version).toBe(5)
  })

  it("reads the latest version again when the save's answer cut a read short", async () => {
    let reads = 0
    fakeApi({
      "POST /dashboards/dash1/panels": savedVersion4(),
      "GET /dashboards/dash1": () =>
        reads++ === 0
          ? new Promise(() => {})
          : envelopeFixture(spec, { version: 5 }),
    })
    const { queryClient, wrapper } = heldDraft()
    const { result } = renderHook(
      () => {
        useQuery(latestDashboardQuery(queryClient, "dash1"))
        return usePatchPanels("dash1")
      },
      { wrapper }
    )
    void queryClient.invalidateQueries({
      queryKey: dashboardKeys.latest("dash1"),
    })

    await act(() =>
      result.current.mutateAsync({
        patch: { delete: ["t9"] },
        summary: "Remove a panel",
        parent_version: 3,
      })
    )

    await waitFor(() => expect(cached(queryClient)?.version.version).toBe(5))
  })

  it("keeps the viewer's unsaved draft after a manual edit is saved", async () => {
    fakeApi({ "POST /dashboards/dash1/panels": savedVersion4() })
    const { queryClient, wrapper } = heldDraft()
    const { result } = renderHook(() => usePatchPanels("dash1"), { wrapper })

    await act(() =>
      result.current.mutateAsync({
        patch: { delete: ["t9"] },
        summary: "Remove a panel",
        parent_version: 3,
      })
    )

    expect(cached(queryClient)?.version.version).toBe(4)
    expect(cached(queryClient)?.draft).toEqual(draft)
  })

  it("keeps the viewer's unsaved draft after a version is restored", async () => {
    fakeApi({ "POST /dashboards/dash1/versions/2/restore": savedVersion4() })
    const { queryClient, wrapper } = heldDraft()
    const { result } = renderHook(() => useRestoreVersion("dash1"), {
      wrapper,
    })

    await act(() =>
      result.current.mutateAsync({ version: 2, parent_version: 3 })
    )

    expect(cached(queryClient)?.version.version).toBe(4)
    expect(cached(queryClient)?.draft).toEqual(draft)
  })
})

describe("reading the latest dashboard", () => {
  it("marks every other run that still shows its draft as open for a new read", async () => {
    const { queryClient } = heldDraft()
    const hold = (id: string, dashboardId: string) =>
      queryClient.setQueryData(observebaseKeys.request(id), {
        id,
        dashboard_id: dashboardId,
        draft: { state: "open" },
      })
    hold("r1", "dash1")
    hold("r0", "dash1")
    hold("other", "dash2")
    fakeApi({
      "GET /dashboards/dash1": {
        ...envelopeFixture(spec, { version: 3 }),
        draft,
      },
    })

    await queryClient.query({
      ...latestDashboardQuery(queryClient, "dash1"),
      staleTime: 0,
    })

    const stale = (id: string) =>
      queryClient.getQueryState(observebaseKeys.request(id))?.isInvalidated
    expect(stale("r0")).toBe(true)
    expect(stale("r1")).toBe(false)
    expect(stale("other")).toBe(false)
  })
})
