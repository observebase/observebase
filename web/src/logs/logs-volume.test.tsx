import { fireEvent, screen, waitFor } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { componentSchemas } from "@/api/schema.zod.gen"
import { fixture } from "@/test/api-fixtures"
import { appProblem } from "@/test/app-router"
import { openLogs, type LogsApp } from "@/test/logs-app"
import { t0 } from "@/test/panel-frames"
import { stubLayout } from "@/test/panel-render"

const minute = 60_000

function at(minutes: number) {
  return new Date(t0 + minutes * minute).toISOString()
}

const volume = fixture(componentSchemas.LogVolume, {
  step_ms: minute,
  total: 10,
  partial: false,
  buckets: [1, 2, 3, 4].map((info, index) => ({
    start: at(index),
    error: 0,
    warning: 0,
    info,
    other: 0,
  })),
})

function address(app: LogsApp) {
  return app.router.state.location.search as Record<string, unknown>
}

async function volumeChart() {
  return screen.findByRole("img", { name: /drag to select a range/ })
}

function drag(chart: HTMLElement, from: number, to: number) {
  vi.spyOn(chart, "getBoundingClientRect").mockReturnValue(
    new DOMRect(0, 0, 400, 48)
  )
  chart.setPointerCapture = vi.fn()
  chart.hasPointerCapture = () => false
  fireEvent.pointerDown(chart, { button: 0, clientX: from, pointerId: 1 })
  fireEvent.pointerMove(chart, { clientX: to, pointerId: 1 })
  fireEvent.pointerUp(chart, { clientX: to, pointerId: 1 })
}

beforeEach(() => stubLayout(1200, 800))
afterEach(() => {
  localStorage.clear()
  vi.restoreAllMocks()
})

describe("the volume over the lines", () => {
  const routes = { "POST /datasources/loki/log-volume": volume }

  it("zooms to a dragged range whose end was moved with the keyboard", async () => {
    const app = openLogs("loki", '{app="api"}', { routes })
    drag(await volumeChart(), 250, 150)
    expect(screen.getByText(/^Selected .+, 5 lines$/)).toBeInTheDocument()
    screen.getByRole("button", { name: /^Selection end/ }).focus()
    await app.user.keyboard("{ArrowRight}")
    expect(screen.getByText(/^Selected .+, 9 lines$/)).toBeInTheDocument()
    await app.user.click(
      screen.getByRole("button", { name: "Zoom to selection" })
    )
    await waitFor(() =>
      expect(address(app)).toMatchObject({ from: at(1), to: at(4) })
    )
  })

  it("drops the selection with Escape and leaves the range alone", async () => {
    const app = openLogs("loki", '{app="api"}', { routes })
    const chart = await volumeChart()
    drag(chart, 50, 350)
    expect(screen.getByText(/^Selected/)).toBeInTheDocument()
    chart.focus()
    await app.user.keyboard("{Escape}")
    expect(screen.queryByText(/^Selected/)).not.toBeInTheDocument()
    expect(address(app)).not.toHaveProperty("from")
  })

  it("does not select on a click that stays in one bar", async () => {
    openLogs("loki", '{app="api"}', { routes })
    drag(await volumeChart(), 50, 60)
    expect(screen.queryByText(/^Selected/)).not.toBeInTheDocument()
  })

  it("counts one line as one line", async () => {
    openLogs("loki", '{app="api"}', {
      routes: {
        "POST /datasources/loki/log-volume": {
          ...volume,
          total: 1,
          buckets: volume.buckets.slice(0, 1),
        },
      },
    })
    expect(
      await screen.findByRole("img", { name: /^1 line: 1 info/ })
    ).toBeInTheDocument()
  })

  it("says which bars were not counted", async () => {
    const app = openLogs("loki", '{app="api"}', {
      routes: {
        "POST /datasources/loki/log-volume": {
          ...volume,
          partial: true,
          counted_from: at(2),
        },
      },
    })
    const chart = await volumeChart()
    expect(screen.getByText(/^The datasource ran out of time/)).toBeVisible()
    chart.focus()
    await app.user.keyboard("{Home}")
    expect(chart).toHaveAccessibleDescription(/Not counted$/)
    await app.user.keyboard("{End}")
    expect(chart).toHaveAccessibleDescription(/4 lines: 4 info$/)
  })

  it("offers a shorter range when counting takes too long", async () => {
    const app = openLogs("loki", '{app="api"}', {
      address: { from: "now-7d", to: "now" },
      routes: {
        "POST /datasources/loki/log-volume": () =>
          appProblem(504, "query_timeout", "The query took too long."),
      },
    })
    expect(
      await screen.findByText(/^The volume query did not finish/, undefined, {
        timeout: 4000,
      })
    ).toBeInTheDocument()
    await app.user.click(
      screen.getByRole("button", { name: "Try the last 15 minutes" })
    )
    await waitFor(() =>
      expect(address(app)).toMatchObject({ from: "now-15m", to: "now" })
    )
  })
})
