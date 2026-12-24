import { screen, waitFor } from "@testing-library/react"
import { describe, expect, it, vi } from "vitest"

import type { Dashboard } from "@/spec"
import {
  envelopeFixture,
  fakeServer,
  renderRoute,
  session,
} from "@/test/dashboard-app"

vi.mock("./use-in-view", () => ({
  useInView: () => ({ seen: false, inView: false }),
}))

const spec: Dashboard = {
  specVersion: "0",
  title: "Checkout",
  time: { from: "now-1h", to: "now" },
  panels: ["s1", "s2"].map((id, index) => ({
    id,
    type: "stat",
    title: `Panel ${id}`,
    gridPos: { x: 0, y: index * 4, w: 12, h: 4 },
    datasource: "ch",
    queries: [{ query: "SELECT 1" }],
  })),
}

describe("inspecting a panel that is out of view", () => {
  it("loads the inspected panel and no other", async () => {
    const server = fakeServer({
      "GET /auth/session": session("editor"),
      "GET /dashboards/{id}": envelopeFixture(spec, { role: "editor" }),
      "GET /dashboards/{id}/versions/{v}/panels/{p}/data": {
        frames: [{ fields: [{ name: "v", type: "number", values: [42] }] }],
      },
    })
    renderRoute("/d/dash1/checkout?inspect=s2")
    await screen.findByRole("heading", { name: /Inspect/ })
    const loaded = (panel: string) =>
      server.calls(
        "GET",
        new RegExp(`/dashboards/dash1/versions/\\d+/panels/${panel}/data$`)
      )
    await waitFor(() => expect(loaded("s2").length).toBeGreaterThan(0))
    expect(loaded("s1")).toHaveLength(0)
  })
})
