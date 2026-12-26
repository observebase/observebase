import { act, waitFor } from "@testing-library/react"
import { afterEach, expect, it, vi } from "vitest"

import showPanelResult from "@/mcp-panel/fixtures/show-panel-result.json"
import { asDashboardSpec } from "@/dashboards/queries"
import { must } from "@/test/must"
import { pageOf } from "@/test/paged"
import { fakeApi, renderSignedIn } from "@/test/signed-in"

import { EvidencePanel } from "./evidence-panel"

afterEach(() => vi.unstubAllGlobals())

it("asks for its data only once it is near the screen", async () => {
  let report: ((entries: { isIntersecting: boolean }[]) => void) | undefined
  vi.stubGlobal(
    "IntersectionObserver",
    class {
      constructor(callback: typeof report) {
        report = callback
      }
      observe() {}
      disconnect() {}
    }
  )
  const { panel, data } = showPanelResult.structuredContent
  const spec = asDashboardSpec({
    specVersion: "0",
    title: "Checkout",
    time: { from: "now-1h", to: "now" },
    panels: [{ ...panel, id: "E1" }],
  })
  const api = fakeApi({
    "GET /datasources": pageOf("datasources", []),
    "GET /runs/f1/answer/panels/E1/data": data,
  })
  await renderSignedIn(
    <EvidencePanel
      answerId="f1"
      panel={must(spec.panels[0])}
      from="2026-11-25T14:00:00Z"
      to="2026-11-25T15:00:00Z"
      height={180}
    />
  )
  const asked = () => api.sent("GET", "/runs/f1/answer/panels/E1/data")
  expect(asked()).toHaveLength(0)
  act(() => must(report)([{ isIntersecting: true }]))
  await waitFor(() => expect(asked()).toHaveLength(1))
})
