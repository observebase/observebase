import type { ReactNode } from "react"
import { QueryClientProvider } from "@tanstack/react-query"
import { act, renderHook, screen, waitFor } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { dashboardKeys, answerKeys, observebaseKeys } from "@/api/keys"
import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture, type Partially } from "@/test/api-fixtures"
import { testQueryClient } from "@/test/render"
import {
  created,
  fakeApi,
  problem,
  renderSignedIn,
  respond,
} from "@/test/signed-in"

import { useSaveBuild } from "./build"
import { BuildWaiting, NothingSaved } from "./build-waiting"
import {
  agentInfoQuery,
  useCreateObservebaseRequest,
  useDeleteChatTurns,
  useMyRequests,
  useObservebaseRequest,
  usePinChat,
  usePollFailures,
  useRenameChat,
  useRetryRequest,
  useSaveAnswer,
  type ObservebaseRequest,
} from "./queries"
import type { RunPageMove } from "./run-page"
import { useRunPageMove } from "./use-run-page-move"
import { useSettledRefresh } from "./use-settled-refresh"

function run(patch: Partially<ObservebaseRequest> = {}): ObservebaseRequest {
  return fixture(componentSchemas.AgentRequest, { id: "r1", ...patch })
}

function hook<T>(use: () => T) {
  const queryClient = testQueryClient()
  const wrapper = ({ children }: { children: ReactNode }) => (
    <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>
  )
  return { ...renderHook(use, { wrapper }), queryClient }
}

describe("observebase requests", () => {
  it("sends a prompt with only the context it was given", async () => {
    const api = fakeApi({ "POST /runs": { request: run() } })
    const { result, queryClient } = hook(() => useCreateObservebaseRequest())

    await act(() =>
      result.current.mutateAsync({
        prompt: "why",
        kind: "investigate",
        chatId: "c1",
        clientId: "k1",
        dashboardId: "d1",
        observationId: "o1",
        panelId: "p1",
        blockId: "b1",
        anchor: fixture(componentSchemas.Anchor, {}),
        from: "now-1h",
        to: "now",
        timeZone: "Europe/Berlin",
        asOf: "2026-01-01T00:00:00Z",
        datasourceUids: ["prom"],
        services: ["checkout"],
        model: "m1",
      })
    )
    await act(() =>
      result.current.mutateAsync({
        kind: "revise",
        appliesFindingId: "f1",
        dashboardId: "d1",
        datasourceUids: [],
        services: [],
      })
    )

    const [first, second] = api.sent("POST", "/runs")
    expect(first?.body).toMatchObject({
      prompt: "why",
      kind: "investigate",
      chat_id: "c1",
      client_id: "k1",
      dashboard_id: "d1",
      observation_id: "o1",
      panel_id: "p1",
      block_id: "b1",
      from: "now-1h",
      to: "now",
      time_zone: "Europe/Berlin",
      as_of: "2026-01-01T00:00:00Z",
      datasource_uids: ["prom"],
      services: ["checkout"],
      model: "m1",
    })
    expect(second?.body).toEqual({
      applies_finding_id: "f1",
      kind: "revise",
      dashboard_id: "d1",
      time_zone: expect.any(String) as string,
    })
    expect(
      queryClient.getQueryData(observebaseKeys.request("r1"))
    ).toMatchObject({
      id: "r1",
    })
  })

  it("refreshes the agent when it turns out to be off", async () => {
    fakeApi({
      "POST /runs": problem(503, "agent_unavailable"),
      "GET /agent": fixture(componentSchemas.AgentInfo, { available: true }),
    })
    const { result, queryClient } = hook(() => useCreateObservebaseRequest())
    await queryClient.query(agentInfoQuery())
    await act(async () => {
      await result.current
        .mutateAsync({ prompt: "x", kind: "ask" })
        .catch(() => undefined)
    })
    expect(
      queryClient.getQueryState(observebaseKeys.agent())?.isInvalidated
    ).toBe(true)
  })

  it("lists one's requests with the filters asked for", async () => {
    const summary = fixture(componentSchemas.RequestSummary, {
      id: "r1",
      status: "succeeded",
    })
    const api = fakeApi({
      "GET /runs": {
        requests: [summary, summary],
        next_cursor: null,
        summary: null,
      },
    })
    const { result } = hook(() =>
      useMyRequests({
        q: "slow",
        pinned: true,
        dashboardId: "d1",
        observationId: "o1",
        chatId: "c1",
        scope: "all",
        states: ["running"],
        anchored: true,
      })
    )
    await waitFor(() => expect(result.current.requests).toHaveLength(1))
    expect(Object.fromEntries(api.requests[0]?.search ?? [])).toEqual({
      q: "slow",
      pinned: "true",
      dashboard_id: "d1",
      observation_id: "o1",
      chat_id: "c1",
      scope: "all",
      state: "running",
      anchored: "true",
      limit: "20",
    })
  })

  it("reads a request and counts its failed polls", async () => {
    fakeApi({ "GET /runs/r1": { request: run({ status: "succeeded" }) } })
    const { result } = hook(() => ({
      request: useObservebaseRequest("r1"),
      failures: usePollFailures("r1"),
    }))
    await waitFor(() => expect(result.current.request.data?.id).toBe("r1"))
    expect(result.current.failures).toBe(0)
  })

  it.each([
    ["  ", null],
    [" Checkout ", "Checkout"],
  ])("renames a chat %j to %j", async (title, sent) => {
    const api = fakeApi({ "PATCH /runs/r1": { request: run() } })
    const { result } = hook(() => useRenameChat("r1"))
    await act(() => result.current.mutateAsync(title))
    expect(api.sent("PATCH", "/runs/r1")[0]?.body).toEqual({ title: sent })
  })

  it("pins, deletes, retries and saves runs", async () => {
    const api = fakeApi({
      "PATCH /runs/r1": { request: run() },
      "POST /runs/r1/archive": undefined,
      "POST /runs/r2/archive": undefined,
      "POST /runs/r1/retry": respond(202, { request: run({ id: "r3" }) }),
      "POST /runs/r1/observation": created({
        observation_id: "o1",
        url: "/o/o1",
        replayed: false,
        outcome: "created",
      }),
    })
    const { result } = hook(() => ({
      pin: usePinChat("r1"),
      remove: useDeleteChatTurns(["r1", "r2"]),
      retry: useRetryRequest("r1"),
      save: useSaveAnswer("r1"),
    }))
    await act(async () => {
      await result.current.pin.mutateAsync(true)
      await result.current.remove.mutateAsync()
      await result.current.retry.mutateAsync()
      await result.current.save.mutateAsync()
    })
    expect(api.sent("PATCH", "/runs/r1")[0]?.body).toEqual({ pinned: true })
    expect(
      api.requests.map((request) => `${request.method} ${request.path}`)
    ).toEqual([
      "PATCH /runs/r1",
      "POST /runs/r1/archive",
      "POST /runs/r2/archive",
      "POST /runs/r1/retry",
      "POST /runs/r1/observation",
    ])
  })

  it("saves a build into its dashboard", async () => {
    const api = fakeApi({
      "POST /runs/r1/build/save": created({
        dashboard_id: "d1",
        version: 2,
        url: "/d/d1",
        replayed: false,
      }),
    })
    const { result } = hook(() => useSaveBuild("r1"))
    await act(() => result.current.mutateAsync())
    expect(api.sent("POST", "/runs/r1/build/save")).toHaveLength(1)
  })
})

describe("refreshing when a run settles", () => {
  it("invalidates the lists and the dashboard once the run stops", () => {
    fakeApi({})
    const { rerender, queryClient } = hook(() => undefined)
    const keys = [
      observebaseKeys.mineAll(),
      dashboardKeys.list(),
      dashboardKeys.revisions("d1"),
      dashboardKeys.latest("d1"),
      answerKeys.savedOnDashboard("d1"),
    ]
    for (const key of keys) queryClient.setQueryData(key, 1)

    const settled = renderHook(
      ({ active }: { active: boolean }) =>
        useSettledRefresh({ active, status: "succeeded", dashboardId: "d1" }),
      {
        initialProps: { active: true },
        wrapper: ({ children }: { children: ReactNode }) => (
          <QueryClientProvider client={queryClient}>
            {children}
          </QueryClientProvider>
        ),
      }
    )
    expect(
      keys.map((key) => queryClient.getQueryState(key)?.isInvalidated)
    ).toEqual([false, false, false, false, false])
    settled.rerender({ active: false })
    expect(
      keys.map((key) => queryClient.getQueryState(key)?.isInvalidated)
    ).toEqual([true, true, true, true, true])
    rerender()
  })
})

describe("moving a run's page", () => {
  function Mover({ decision }: { decision: RunPageMove }) {
    useRunPageMove(decision)
    return <p>page</p>
  }

  const toDashboard: RunPageMove = {
    move: "replace",
    to: { kind: "dashboard", dashboardId: "d1", chatId: "c1" },
  }

  it.each<[RunPageMove, string]>([
    [{ move: "stay" }, "/c/r1"],
    [{ move: "replace", to: { kind: "chat", requestId: "r2" } }, "/c/r2"],
    [{ move: "replace", to: { kind: "build", requestId: "r2" } }, "/b/r2"],
  ])("follows %j", async (decision, path) => {
    fakeApi({})
    const { router } = await renderSignedIn(<Mover decision={decision} />, {
      url: "/c/r1",
    })
    await waitFor(() => expect(router.state.location.pathname).toBe(path))
  })

  it("refreshes the chat before opening the dashboard with it", async () => {
    const api = fakeApi({
      "GET /chats/c1": fixture(componentSchemas.ChatDetail, {
        chat: { id: "c1" },
      }),
    })
    const { router } = await renderSignedIn(<Mover decision={toDashboard} />, {
      url: "/c/r1",
    })
    await waitFor(() => expect(router.state.location.pathname).toBe("/d/d1"))
    expect(router.state.location.search).toEqual({ tab: "chat", chat: "c1" })
    expect(api.sent("GET", "/chats/c1")).toHaveLength(1)
  })

  it("opens a dashboard it already knows on the draft's new holder, read once", async () => {
    const heldBy = (holder: string) =>
      fixture(componentSchemas.DashboardView, { draft: { run_id: holder } })
    const queryClient = testQueryClient()
    queryClient.setQueryData(dashboardKeys.latest("d1"), heldBy("r1"))
    const api = fakeApi({ "GET /dashboards/d1": heldBy("r2") })
    const { router } = await renderSignedIn(<Mover decision={toDashboard} />, {
      url: "/c/r1",
      queryClient,
    })
    await waitFor(() => expect(router.state.location.pathname).toBe("/d/d1"))
    expect(queryClient.getQueryData(dashboardKeys.latest("d1"))).toMatchObject({
      draft: { run_id: "r2" },
    })
    expect(api.sent("GET", "/dashboards/d1")).toHaveLength(1)
  })

  it("opens the dashboard when neither it nor the chat can be read again", async () => {
    fakeApi({})
    const { router } = await renderSignedIn(<Mover decision={toDashboard} />, {
      url: "/c/r1",
    })
    await waitFor(() => expect(router.state.location.pathname).toBe("/d/d1"))
  })
})

describe("build placeholders", () => {
  it("shows the build frames, and when nothing was saved", async () => {
    fakeApi({})
    await renderSignedIn(
      <>
        <BuildWaiting />
        <NothingSaved />
      </>
    )
    expect(screen.getByText("Waiting for the first panel")).toBeVisible()
    expect(screen.getByText("Nothing was saved.")).toBeVisible()
    expect(
      screen.getByRole("link", { name: "Back to Observebase" })
    ).toHaveAttribute("href", "/ask")
  })
})
