import { act, screen, waitFor } from "@testing-library/react"
import { beforeEach, describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { invalidateSession } from "@/lib/auth"
import type { Dashboard } from "@/spec"
import { fixture } from "@/test/api-fixtures"
import {
  envelopeFixture,
  fakeServer,
  renderRoute,
  session,
} from "@/test/dashboard-app"
import { FakeEventSource } from "@/test/fake-event-source"
import { must } from "@/test/must"

const dashboard: Dashboard = {
  specVersion: "0",
  title: "Checkout",
  time: { from: "now-1h", to: "now" },
  panels: [],
}

const event = fixture(componentSchemas.ActivityEvent, {
  seq: 7,
  type: "run.failed",
  target: { kind: "run", id: "r1" },
  folder_id: "f1",
  actor: { kind: "user", id: "u1", name: "Ada", label: "Ada" },
})

function activityStreams() {
  return FakeEventSource.instances.filter(
    (source) => source.url === "/api/v1/activity/stream"
  )
}

function open(url: string, routes: Parameters<typeof fakeServer>[0] = {}) {
  const inbox = { unread: 0 }
  const server = fakeServer({
    "GET /auth/session": session("editor"),
    "GET /dashboards/{id}": envelopeFixture(dashboard),
    "GET /inbox": () => ({
      items: [],
      next_cursor: null,
      unread_count: inbox.unread,
    }),
    ...routes,
  })
  return { ...renderRoute(url), server, inbox }
}

beforeEach(() => {
  FakeEventSource.instances = []
  invalidateSession()
})

describe("the signed-in activity stream", () => {
  it("brings a new inbox item to a dashboard page without a poll", async () => {
    const { server, inbox } = open("/d/dash1/checkout")
    expect(
      await screen.findAllByRole("button", { name: "Inbox" })
    ).not.toHaveLength(0)
    await waitFor(() =>
      expect(server.calls("GET", "/inbox")).not.toHaveLength(0)
    )
    expect(activityStreams()).toHaveLength(1)

    inbox.unread = 1
    act(() => must(activityStreams()[0]).emit("activity", event))

    expect(
      await screen.findAllByRole("button", { name: "Inbox, 1 unread" })
    ).not.toHaveLength(0)
  })

  async function openDashboard() {
    const app = open("/d/dash1/checkout")
    await waitFor(() =>
      expect(app.server.calls("GET", "/inbox")).not.toHaveLength(0)
    )
    await waitFor(() => expect(activityStreams()).toHaveLength(1))
    const stream = must(activityStreams()[0])
    act(() => stream.emit("ready"))
    return { ...app, stream }
  }

  it("catches the inbox up when the browser reconnects after a server restart", async () => {
    const { inbox, stream } = await openDashboard()
    act(() => stream.emit("closed", { reason: "stopping" }))
    stream.readyState = FakeEventSource.CONNECTING
    act(() => stream.onerror?.())
    inbox.unread = 1

    stream.readyState = FakeEventSource.OPEN
    act(() => stream.emit("ready"))

    expect(
      await screen.findAllByRole("button", { name: "Inbox, 1 unread" })
    ).not.toHaveLength(0)
  })

  it("catches the inbox up when the app replaces a dropped stream", async () => {
    const { inbox, stream } = await openDashboard()
    stream.readyState = FakeEventSource.CLOSED
    act(() => stream.onerror?.())
    inbox.unread = 1

    await waitFor(() => expect(activityStreams()).toHaveLength(2))
    act(() => must(activityStreams()[1]).emit("ready"))

    expect(
      await screen.findAllByRole("button", { name: "Inbox, 1 unread" })
    ).not.toHaveLength(0)
  })

  it("is one stream across shell pages and dashboards", async () => {
    const { router } = open("/preferences")
    await waitFor(() => expect(activityStreams()).toHaveLength(1))
    const stream = must(activityStreams()[0])

    await act(() => router.navigate({ href: "/d/dash1/checkout" }))
    expect(
      await screen.findByRole("heading", { name: "Checkout" })
    ).toBeInTheDocument()
    await act(() => router.navigate({ href: "/preferences" }))

    expect(activityStreams()).toEqual([stream])
    expect(stream.closed).toBe(false)
  })

  it("opens none for a signed-out visitor", async () => {
    const { router } = open("/d/dash1/checkout", {
      "GET /auth/session": { authenticated: false },
    })
    await waitFor(() => expect(router.state.location.pathname).toBe("/login"))
    await waitFor(() => expect(router.state.status).toBe("idle"))
    expect(activityStreams()).toHaveLength(0)
  })
})
