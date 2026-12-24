import { screen, waitFor } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture, type Partially } from "@/test/api-fixtures"
import { editor, fakeApi, problem, renderSignedIn } from "@/test/signed-in"

import { BuildPage } from "./build-page"
import type { ObservebaseRequest } from "./queries"

function run(patch: Partially<ObservebaseRequest> = {}) {
  return {
    request: fixture(componentSchemas.AgentRequest, {
      id: "r1",
      kind: "build",
      intent: "ask",
      base_version: null,
      dashboard_id: null,
      state: "running",
      status: "running",
      requested_by: { kind: "user", id: editor.id, name: editor.name },
      created_at: "2026-11-25T14:00:00Z",
      ...patch,
    }),
  }
}

const build = { saves: 1, panels: 1, planned_panels: 3, title: "Checkout" }

const spec = {
  specVersion: "0",
  title: "Checkout health",
  time: { from: "now-1h", to: "now" },
  panels: [
    {
      id: "notes",
      type: "text",
      title: "Notes",
      gridPos: { x: 0, y: 0, w: 12, h: 4 },
      content: "Built by the agent",
    },
  ],
}

describe("BuildPage", () => {
  it("shows the panels saved so far while the build runs", async () => {
    const api = fakeApi({
      "GET /runs/r1": run({ build }),
      "GET /runs/r1/build": {
        build: fixture(componentSchemas.AgentBuild, {
          request_id: "r1",
          saves: 1,
          panels: 1,
          planned_panels: 3,
          spec,
        }),
      },
    })
    await renderSignedIn(<BuildPage requestId="r1" />, { url: "/b/r1" })

    expect(
      await screen.findByRole("heading", { name: "Checkout health" })
    ).toBeInTheDocument()
    expect(await screen.findByText("Built by the agent")).toBeInTheDocument()
    await waitFor(() =>
      expect(document.title).toBe("Building Checkout health - Observebase")
    )
    expect(api.sent("GET", "/runs/r1/build")).toHaveLength(1)
  })

  it("waits for the first panel of a new dashboard", async () => {
    fakeApi({ "GET /runs/r1": run({ build: { ...build, panels: 0 } }) })
    await renderSignedIn(<BuildPage requestId="r1" />, { url: "/b/r1" })
    expect(
      await screen.findByText("Waiting for the first panel")
    ).toBeInTheDocument()
    await waitFor(() =>
      expect(document.title).toBe("Building Checkout - Observebase")
    )
  })

  it("says nothing was saved when a build stops empty", async () => {
    fakeApi({
      "GET /runs/r1": run({
        state: "failed",
        status: "failed",
        result_kind: "none",
        dashboard_id: "d1",
      }),
    })
    await renderSignedIn(<BuildPage requestId="r1" />, { url: "/b/r1" })
    expect(await screen.findByText("Nothing was saved.")).toBeInTheDocument()
  })

  it("explains a chat the viewer cannot open", async () => {
    fakeApi({ "GET /runs/r1": problem(404, "not_found") })
    await renderSignedIn(<BuildPage requestId="r1" />, { url: "/b/r1" })
    expect(
      (await screen.findAllByText(/You can't open this chat/)).length
    ).toBeGreaterThan(0)
  })

  it("sends a build page with nothing built back to its chat", async () => {
    fakeApi({ "GET /runs/r1": run({ state: "queued", status: "queued" }) })
    const { router } = await renderSignedIn(<BuildPage requestId="r1" />, {
      url: "/b/r1",
    })
    await waitFor(() => expect(router.state.location.pathname).toBe("/c/r1"))
  })
})
