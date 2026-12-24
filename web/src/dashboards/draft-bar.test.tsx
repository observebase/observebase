import { act, screen, waitFor, within } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import type { Dashboard } from "@/spec"
import { fixture } from "@/test/api-fixtures"
import {
  envelopeFixture,
  fakeServer,
  json,
  problem,
  renderRoute,
  session,
} from "@/test/dashboard-app"
import { FakeEventSource } from "@/test/fake-event-source"

import { useLayoutStore } from "./edit/layout-store"

const saved: Dashboard = {
  specVersion: "0",
  title: "Checkout",
  time: { from: "now-1h", to: "now" },
  panels: [
    {
      id: "t1",
      type: "text",
      title: "Notes",
      gridPos: { x: 0, y: 0, w: 12, h: 4 },
      content: "Saved notes",
    },
  ],
}

const drafted = {
  specVersion: "0",
  title: "Checkout",
  time: { from: "now-1h", to: "now" },
  panels: [
    {
      id: "t1",
      type: "text",
      title: "Notes",
      gridPos: { x: 0, y: 0, w: 12, h: 4 },
      content: "Drafted notes",
    },
  ],
}

function draft(canSave: "version" | "proposal" | null = "version") {
  return {
    run_id: "r1",
    saves: 3,
    base_version: 3,
    summary: "Notes say more",
    panels_changed: ["t1"],
    can_save: canSave,
  }
}

function envelope(held: ReturnType<typeof draft> | null) {
  return { ...envelopeFixture(saved, { version: 3 }), draft: held }
}

const build = {
  build: fixture(componentSchemas.AgentBuild, {
    request_id: "r1",
    saves: 3,
    panels: 1,
    planned_panels: 1,
    spec: drafted,
  }),
}

function open(routes: Parameters<typeof fakeServer>[0] = {}) {
  const server = fakeServer({
    "GET /auth/session": session("editor"),
    "GET /dashboards/{id}": envelope(draft()),
    "GET /runs/r1/build": build,
    ...routes,
  })
  const app = renderRoute("/d/dash1/checkout")
  return { ...app, server }
}

beforeEach(() => {
  FakeEventSource.instances = []
})

afterEach(() => {
  useLayoutStore.getState().end()
})

describe("an unsaved draft on the dashboard", () => {
  it("shows the draft under its bar and switches to the saved version", async () => {
    const { user } = open()
    const bar = await screen.findByRole("region", { name: "Unsaved changes" })
    expect(
      within(bar).getByText("Changed, not saved: Notes say more")
    ).toBeVisible()
    expect(await screen.findByText("Drafted notes")).toBeInTheDocument()
    expect(screen.queryByText("Saved notes")).toBeNull()
    await user.click(within(bar).getByRole("radio", { name: "Saved" }))
    expect(await screen.findByText("Saved notes")).toBeInTheDocument()
    expect(screen.queryByText("Drafted notes")).toBeNull()
  })

  it("saves the draft as the next version", async () => {
    let held: ReturnType<typeof draft> | null = draft()
    const { server, user } = open({
      "GET /dashboards/{id}": () => envelope(held),
      "POST /runs/r1/build/save": () => {
        held = null
        return json(
          { dashboard_id: "dash1", version: 4, url: "", replayed: false },
          201
        )
      },
    })
    const bar = await screen.findByRole("region", { name: "Unsaved changes" })
    await user.click(
      within(bar).getByRole("button", { name: "Save as version 4" })
    )
    await waitFor(() =>
      expect(server.calls("POST", "/runs/r1/build/save")).toHaveLength(1)
    )
    await waitFor(() =>
      expect(
        screen.queryByRole("region", { name: "Unsaved changes" })
      ).toBeNull()
    )
  })

  it.each([
    ["proposal", "Propose changes"],
    [null, null],
  ] as const)(
    "labels saving a draft the caller can save as %s",
    async (canSave, label) => {
      open({ "GET /dashboards/{id}": envelope(draft(canSave)) })
      const bar = await screen.findByRole("region", { name: "Unsaved changes" })
      const buttons = within(bar)
        .getAllByRole("button")
        .map((button) => button.textContent)
      expect(buttons).toEqual(label === null ? ["Discard"] : [label, "Discard"])
    }
  )

  it("names the conflicting panels and keeps the draft", async () => {
    const { user } = open({
      "POST /runs/r1/build/save": problem(409, "version_conflict", {
        latest_version: 4,
        conflicts: [
          { kind: "panel", id: "t1", reason: "both_changed", message: "x" },
        ],
      }),
    })
    const bar = await screen.findByRole("region", { name: "Unsaved changes" })
    await user.click(
      within(bar).getByRole("button", { name: "Save as version 4" })
    )
    expect(await within(bar).findByRole("alert")).toHaveTextContent(
      'The dashboard changed since these changes started, in "Notes". Your changes are kept.'
    )
    expect(screen.getByText("Drafted notes")).toBeInTheDocument()
  })

  it("discards the draft after a confirm", async () => {
    let held: ReturnType<typeof draft> | null = draft()
    const { server, user } = open({
      "GET /dashboards/{id}": () => envelope(held),
      "DELETE /runs/r1/build": () => {
        held = null
        return {
          request: fixture(componentSchemas.AgentRequest, {
            id: "r1",
            dashboard_id: "dash1",
            result_kind: "draft",
            draft: {
              state: "discarded",
              summary: "Notes say more",
              carried_to: null,
              version: null,
              proposal_id: null,
            },
          }),
        }
      },
    })
    const bar = await screen.findByRole("region", { name: "Unsaved changes" })
    await user.click(within(bar).getByRole("button", { name: "Discard" }))
    const confirm = await screen.findByRole("alertdialog", {
      name: "Discard these changes?",
    })
    await user.click(within(confirm).getByRole("button", { name: "Discard" }))
    await waitFor(() =>
      expect(server.calls("DELETE", "/runs/r1/build")).toHaveLength(1)
    )
    expect(await screen.findByText("Saved notes")).toBeInTheDocument()
    expect(screen.queryByRole("region", { name: "Unsaved changes" })).toBeNull()
  })

  it("appears without a reload when the follow-up ends", async () => {
    let held: ReturnType<typeof draft> | null = null
    open({ "GET /dashboards/{id}": () => envelope(held) })
    expect(await screen.findByText("Saved notes")).toBeInTheDocument()
    const stream = FakeEventSource.open().find((source) =>
      source.url.includes("dash1")
    )
    held = draft()
    act(() => {
      stream?.emit("revision.updated", { dashboard_id: "dash1" })
    })
    expect(
      await screen.findByRole("region", { name: "Unsaved changes" })
    ).toBeVisible()
    expect(await screen.findByText("Drafted notes")).toBeInTheDocument()
  })
})
