import { screen, waitFor } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import type { Dashboard } from "@/spec"
import {
  envelopeFixture,
  fakeServer,
  renderRoute,
  session,
} from "@/test/dashboard-app"

const spec: Dashboard = {
  specVersion: "0",
  title: "Checkout",
  time: { from: "now-1h", to: "now" },
  panels: [
    {
      id: "s1",
      type: "stat",
      title: "Errors",
      gridPos: { x: 0, y: 0, w: 12, h: 4 },
      datasource: "ch",
      queries: [{ query: "SELECT 1" }],
    },
  ],
}

const scrolled = vi.fn()

beforeEach(() => {
  scrolled.mockClear()
  Element.prototype.scrollIntoView = function (options) {
    scrolled(this, options)
  }
})

afterEach(() => {
  vi.restoreAllMocks()
})

describe("closing the panel editor", () => {
  it("returns focus to the panel without scrolling, then brings the panel into view", async () => {
    fakeServer({
      "GET /auth/session": session("editor"),
      "GET /dashboards/{id}": envelopeFixture(spec, { role: "editor" }),
      "GET /dashboards/{id}/versions/{v}/panels/{p}/data": {
        frames: [{ fields: [{ name: "v", type: "number", values: [1] }] }],
      },
      "GET /folders": { folders: [] },
    })
    const focus = vi.spyOn(HTMLElement.prototype, "focus")
    const { user } = renderRoute("/d/dash1/checkout?panel=s1&edit=query")
    await user.click(await screen.findByRole("button", { name: "Close panel" }))

    const frame = document.querySelector('[data-panel-id="s1"]')
    await waitFor(() =>
      expect(scrolled).toHaveBeenCalledWith(frame, { block: "nearest" })
    )
    const trigger = document.querySelector('[data-panel-menu="s1"]')
    const returned = focus.mock.contexts.indexOf(trigger)
    expect(returned).toBeGreaterThanOrEqual(0)
    expect(focus.mock.calls[returned]).toEqual([{ preventScroll: true }])
  })
})
