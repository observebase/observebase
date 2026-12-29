import { act, screen } from "@testing-library/react"
import { Toaster } from "sonner"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { dashboardKeys } from "@/api/keys"
import { refreshSession } from "@/lib/auth"
import { must } from "@/panels/must"
import { FakeEventSource } from "@/test/fake-event-source"
import {
  envelopeFixture,
  fakeServer,
  problem,
  session,
} from "@/test/fake-server"
import { renderWithProviders, testQueryClient } from "@/test/render"

import { panelRequestLimiter } from "../limiter"
import { useDeletedDashboards } from "./deleted-store"
import { useLiveDashboardStreams } from "./live-streams"
import { useDashboardEvents } from "./use-dashboard-events"

const spec = {
  specVersion: "0" as const,
  title: "Shop",
  time: { from: "now-1h", to: "now" },
  panels: [],
}

function Probe({ pinned }: { pinned?: number | undefined }) {
  const { status } = useDashboardEvents("dash1", { pinnedVersion: pinned })
  return (
    <>
      <p>status: {status}</p>
      <Toaster />
    </>
  )
}

const settle = () => act(() => vi.advanceTimersByTimeAsync(0))

function stream() {
  return must(FakeEventSource.open().at(-1))
}

function emit(name: string, data?: unknown) {
  act(() => stream().emit(name, data))
}

async function live(
  routes: Parameters<typeof fakeServer>[0] = {},
  pinned?: number
) {
  const server = fakeServer({
    "GET /auth/session": session("editor"),
    "GET /dashboards/{id}": envelopeFixture(spec),
    ...routes,
  })
  const queryClient = testQueryClient()
  queryClient.setQueryData(dashboardKeys.latest("dash1"), envelopeFixture(spec))
  const invalidated: unknown[] = []
  const invalidate = queryClient.invalidateQueries.bind(queryClient)
  vi.spyOn(queryClient, "invalidateQueries").mockImplementation(
    (filters, options) => {
      invalidated.push(filters?.queryKey)
      return invalidate(filters, options)
    }
  )
  const app = renderWithProviders(<Probe pinned={pinned} />, {
    queryClient,
    route: { path: "/d/$dashboardId/{-$slug}", url: "/d/dash1/shop?version=2" },
  })
  await settle()
  emit("ready", { dashboard_id: "dash1", latest_version: 3 })
  await settle()
  invalidated.length = 0
  return { ...app, server, queryClient, invalidated }
}

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout", "Date"] })
  FakeEventSource.instances.length = 0
})

afterEach(() => {
  vi.useRealTimers()
  useDeletedDashboards.setState({ deletedBy: {}, heldDrafts: {} })
})

function queuePanelRequests(count: number) {
  let started = 0
  const answers: (() => void)[] = []
  const done = Array.from({ length: count }, () =>
    panelRequestLimiter.run(() => {
      started++
      return new Promise<void>((resolve) => answers.push(resolve))
    })
  )
  return {
    started: () => started,
    finish: async () => {
      for (const answer of answers) answer()
      await Promise.all(done)
    },
  }
}

function setHidden(hidden: boolean) {
  vi.spyOn(document, "hidden", "get").mockReturnValue(hidden)
  act(() => {
    document.dispatchEvent(new Event("visibilitychange"))
  })
}

const latest = ["dashboards", "dash1", "latest"]
const history = ["dashboards", "dash1", "history"]
const revisions = ["dashboards", "dash1", "revisions"]
const list = ["dashboards", "list"]

describe("the dashboard event stream", () => {
  it("goes live on ready and refetches only when it is behind", async () => {
    const { invalidated } = await live()
    expect(screen.getByText("status: live")).toBeInTheDocument()
    expect(stream().url).toBe("/api/v1/dashboards/dash1/events")
    emit("ready", { dashboard_id: "dash1", latest_version: 5 })
    expect(invalidated).toEqual(
      expect.arrayContaining([latest, list, history, revisions])
    )
  })

  it.each([
    ["resync", [latest, history, revisions, ["proposals"]]],
    ["dashboard.moved", [latest, list]],
    ["comment.created", [expect.arrayContaining(["dashboard:dash1"])]],
    [
      "revision.updated",
      [revisions, expect.arrayContaining(["dashboard:dash1"])],
    ],
    ["proposal.updated", [["proposals"]]],
  ])("invalidates what %s changed", async (name, keys) => {
    const { invalidated } = await live()
    emit(name, { dashboard_id: "dash1" })
    expect(invalidated).toEqual(expect.arrayContaining(keys))
  })

  it("announces a newer version once and ignores an older one", async () => {
    const { invalidated } = await live()
    emit("version.created", {
      dashboard_id: "dash1",
      version: 3,
      summary: "Old",
      author: { name: "Ada" },
    })
    expect(invalidated).toEqual([])
    emit("version.created", {
      dashboard_id: "dash1",
      version: 4,
      summary: "Fix",
      author: { name: "Bo" },
    })
    await settle()
    expect(screen.getByText("Updated to version 4")).toBeInTheDocument()
    expect(screen.getByText("Fix by Bo")).toBeInTheDocument()
    expect(invalidated).toEqual(expect.arrayContaining([latest, history, list]))
  })

  it("offers the latest version to a viewer of an older one", async () => {
    const { router } = await live({}, 2)
    emit("version.created", {
      dashboard_id: "dash1",
      version: 4,
      summary: "",
      author: { name: "Bo" },
    })
    await settle()
    expect(screen.getByText("Version 4 is available")).toBeInTheDocument()
    expect(screen.getByText("By Bo")).toBeInTheDocument()
    act(() => screen.getByRole("button", { name: "View latest" }).click())
    await settle()
    expect(router?.state.location.search).toEqual({})
  })

  it("marks the dashboard deleted when its deletion is announced and confirmed", async () => {
    const { queryClient } = await live({
      "GET /dashboards/{id}": problem(404, "not_found"),
    })
    emit("dashboard.deleted", { dashboard_id: "dash1", author: { name: "Bo" } })
    await settle()
    expect(screen.getByText("Bo deleted this dashboard")).toBeInTheDocument()
    expect(useDeletedDashboards.getState().deletedBy).toEqual({ dash1: "Bo" })
    expect(queryClient.getQueryData(latest)).toBeUndefined()
  })

  it("reopens at once when the server ends the stream's lifetime", async () => {
    await live()
    const first = stream()
    emit("closed", { reason: "lifetime" })
    expect(first.closed).toBe(true)
    expect(stream()).not.toBe(first)
  })

  it("drops the dashboard when access is lost", async () => {
    const { queryClient } = await live({
      "GET /dashboards/{id}": problem(403, "forbidden"),
    })
    emit("closed", { reason: "access_lost" })
    await settle()
    expect(queryClient.getQueryData(latest)).toBeUndefined()
    expect(FakeEventSource.open()).toEqual([])
  })

  it("keeps the dashboard and retries after a transient close", async () => {
    await live()
    emit("closed", { reason: "access_lost" })
    await settle()
    await act(() => vi.advanceTimersByTimeAsync(1_000))
    expect(FakeEventSource.open()).toHaveLength(1)
  })

  it("does not reconnect when the page closes during the check", async () => {
    let answer = () => {}
    const { server, unmount } = await live({
      "GET /dashboards/{id}": () =>
        new Promise((resolve) => {
          answer = () => resolve(envelopeFixture(spec))
        }),
    })
    emit("closed", { reason: "access_lost" })
    await settle()
    unmount()
    const asked = server.calls("GET", "/auth/session").length
    answer()
    await settle()
    expect(server.calls("GET", "/auth/session")).toHaveLength(asked)
  })

  it("reports reconnecting after a grace period and retries with backoff", async () => {
    const { server } = await live()
    const first = stream()
    first.readyState = FakeEventSource.CONNECTING
    act(() => first.onerror?.())
    await act(() => vi.advanceTimersByTimeAsync(2_000))
    expect(screen.getByText("status: reconnecting")).toBeInTheDocument()
    first.readyState = FakeEventSource.CLOSED
    act(() => first.onerror?.())
    await settle()
    expect(server.calls("GET", "/auth/session").length).toBeGreaterThan(0)
    await act(() => vi.advanceTimersByTimeAsync(1_000))
    expect(stream()).not.toBe(first)
    emit("ready", { dashboard_id: "dash1", latest_version: 3 })
    expect(screen.getByText("status: live")).toBeInTheDocument()
  })

  it("drops the last person's data when it reconnects as another person", async () => {
    let signedIn = session("editor")
    const { queryClient } = await live({ "GET /auth/session": () => signedIn })
    await refreshSession()
    queryClient.setQueryData(["observation"], "read by Ada")
    const dev = { ...signedIn.principal, id: "u2", name: "Dev" }
    signedIn = { ...signedIn, principal: dev }
    const dropped = stream()
    dropped.readyState = FakeEventSource.CLOSED
    act(() => dropped.onerror?.())
    await settle()
    expect(queryClient.getQueryData(["observation"])).toBeUndefined()
  })

  it("stops retrying when the session has ended", async () => {
    await live({ "GET /auth/session": { authenticated: false } })
    emit("closed", { reason: "other" })
    await act(() => vi.advanceTimersByTimeAsync(30_000))
    expect(FakeEventSource.open()).toEqual([])
  })

  it("closes while the tab stays hidden and reopens when shown", async () => {
    await live()
    const hidden = vi.spyOn(document, "hidden", "get").mockReturnValue(true)
    act(() => {
      document.dispatchEvent(new Event("visibilitychange"))
    })
    await act(() => vi.advanceTimersByTimeAsync(15_000))
    expect(FakeEventSource.open()).toEqual([])
    expect(screen.getByText("status: connecting")).toBeInTheDocument()
    hidden.mockReturnValue(false)
    act(() => {
      document.dispatchEvent(new Event("visibilitychange"))
    })
    expect(FakeEventSource.open()).toHaveLength(1)
    act(() => {
      window.dispatchEvent(new Event("pagehide"))
    })
    expect(FakeEventSource.open()).toEqual([])
  })

  it("counts as live from ready until it drops, closes, hides or unmounts", async () => {
    const isLive = () =>
      useLiveDashboardStreams.getState().liveSince.dash1 !== undefined
    const ready = () =>
      emit("ready", { dashboard_id: "dash1", latest_version: 3 })
    const { unmount } = await live()
    expect(isLive()).toBe(true)

    act(() => {
      stream().readyState = FakeEventSource.CONNECTING
      stream().onerror?.()
    })
    expect(isLive()).toBe(false)
    ready()
    expect(isLive()).toBe(true)

    act(() => stream().emit("closed", { reason: "lifetime" }))
    expect(isLive()).toBe(false)
    await settle()
    ready()
    expect(isLive()).toBe(true)

    setHidden(true)
    await act(() => vi.advanceTimersByTimeAsync(15_000))
    expect(isLive()).toBe(false)
    setHidden(false)
    ready()
    expect(isLive()).toBe(true)

    unmount()
    expect(isLive()).toBe(false)
  })

  it("runs one panel request fewer while its stream is open", async () => {
    const { unmount } = await live()
    const panels = queuePanelRequests(4)
    expect(panels.started()).toBe(3)
    emit("closed", { reason: "lifetime" })
    expect(panels.started()).toBe(3)
    unmount()
    expect(panels.started()).toBe(4)
    await panels.finish()
  })

  it.each([
    ["hidden for 15 seconds", () => setHidden(true)],
    ["closed for lost access", () => emit("closed", { reason: "access_lost" })],
    [
      "dropped for good",
      () => {
        stream().readyState = FakeEventSource.CLOSED
        act(() => stream().onerror?.())
      },
    ],
  ])("gives the connection back once the stream is %s", async (_, close) => {
    await live({ "GET /auth/session": { authenticated: false } })
    const panels = queuePanelRequests(4)
    expect(panels.started()).toBe(3)
    close()
    await act(() => vi.advanceTimersByTimeAsync(15_000))
    expect(FakeEventSource.open()).toEqual([])
    expect(panels.started()).toBe(4)
    await panels.finish()
  })
})
