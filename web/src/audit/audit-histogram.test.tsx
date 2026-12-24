import { QueryClient, QueryClientProvider } from "@tanstack/react-query"
import { act, fireEvent, render, screen, within } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { afterEach, describe, expect, it, vi } from "vitest"

import { must } from "@/test/must"

import { AuditHistogram } from "./audit-histogram"
import type { BucketRange } from "./histogram"
import { auditHistogramQuery } from "./queries"

const window_ = {
  q: "",
  since: "2026-12-01T08:30:00.000Z",
  until: "2026-12-01T11:15:00.000Z",
}
const buckets = [
  { time: "2026-12-01T08:00:00Z", count: 1 },
  { time: "2026-12-01T09:00:00Z", count: 0 },
  { time: "2026-12-01T10:00:00Z", count: 4 },
  { time: "2026-12-01T11:00:00Z", count: 2 },
]

function draw({ coarse = false } = {}) {
  const real = window.matchMedia.bind(window)
  vi.spyOn(window, "matchMedia").mockImplementation((query) =>
    Object.defineProperty(real(query), "matches", {
      value: coarse && query.includes("coarse"),
    })
  )
  const client = new QueryClient()
  client.setQueryData(auditHistogramQuery(window_).queryKey, {
    step_ms: 3_600_000,
    total: 7,
    buckets,
    form: "kql",
    since: window_.since,
    until: window_.until,
    warnings: [],
  })
  client.setDefaultOptions({ queries: { staleTime: Infinity } })
  const ranges: BucketRange[] = []
  render(
    <QueryClientProvider client={client}>
      <AuditHistogram
        window={window_}
        liveCount={2}
        onRange={(range) => ranges.push(range)}
      />
    </QueryClientProvider>
  )
  const group = screen.getByRole("group", { name: /Audit events per hour/ })
  vi.spyOn(group, "getBoundingClientRect").mockReturnValue(
    new DOMRect(0, 0, 400, 48)
  )
  Object.assign(group, {
    setPointerCapture: () => {},
    hasPointerCapture: () => true,
    releasePointerCapture: () => {},
  })
  const at = (bar: number) => ({ clientX: bar * 100 + 50, pointerId: 1 })
  return {
    user: userEvent.setup(),
    group,
    ranges,
    bars: within(group).getAllByRole("button"),
    press: (bar: number, button = 0) =>
      fireEvent.pointerDown(group, { ...at(bar), button }),
    move: (bar: number) => fireEvent.pointerMove(group, at(bar)),
    release: (bar: number) => fireEvent.pointerUp(group, at(bar)),
  }
}

afterEach(() => {
  vi.restoreAllMocks()
})

describe("choosing a range on the audit histogram", () => {
  it("counts the events that arrived live in the total", () => {
    draw()
    expect(screen.getByText("9 events, per hour")).toBeInTheDocument()
  })

  it("takes the bars dragged over in either direction, inside the searched range", () => {
    const chart = draw()
    chart.press(3)
    chart.move(1)
    chart.release(1)
    chart.press(0)
    chart.move(1)
    chart.release(1)
    expect(chart.ranges).toEqual([
      { from: "2026-12-01T09:00:00.000Z", to: "2026-12-01T11:15:00.000Z" },
      { from: "2026-12-01T08:30:00.000Z", to: "2026-12-01T10:00:00.000Z" },
    ])
  })

  it("takes only the first bar on a touch screen, where a drag scrolls", () => {
    const chart = draw({ coarse: true })
    chart.press(2)
    chart.move(0)
    chart.release(0)
    expect(chart.ranges).toEqual([
      { from: "2026-12-01T10:00:00.000Z", to: "2026-12-01T11:00:00.000Z" },
    ])
  })

  it("chooses nothing with another button, a hover or a cancelled drag", () => {
    const chart = draw()
    chart.press(1, 2)
    chart.release(1)
    chart.move(2)
    chart.release(2)
    chart.press(0)
    fireEvent.pointerCancel(chart.group)
    chart.release(3)
    expect(chart.ranges).toEqual([])
  })

  it("names the bar under the pointer until it leaves", () => {
    const chart = draw()
    chart.move(2)
    expect(screen.getByRole("tooltip")).toHaveTextContent("4 events")
    chart.move(0)
    expect(screen.getByRole("tooltip")).toHaveTextContent("1 event")
    fireEvent.pointerLeave(chart.group)
    expect(screen.queryByRole("tooltip")).not.toBeInTheDocument()
  })

  it("forgets a range started from the keyboard on Escape or a plain arrow", async () => {
    const chart = draw()
    act(() => must(chart.bars[0]).focus())
    await chart.user.keyboard("{Shift>}{ArrowRight}{ArrowRight}{/Shift}")
    await chart.user.keyboard("{Escape}{Enter}")
    await chart.user.keyboard("{Shift>}{ArrowLeft}{/Shift}{ArrowLeft} ")
    expect(chart.ranges).toEqual([
      { from: "2026-12-01T10:00:00.000Z", to: "2026-12-01T11:00:00.000Z" },
      { from: "2026-12-01T08:30:00.000Z", to: "2026-12-01T09:00:00.000Z" },
    ])
  })

  it("comes back to the last bar used when tabbing in", async () => {
    const chart = draw()
    await chart.user.tab()
    expect(chart.bars[3]).toHaveFocus()
    await chart.user.keyboard("{Home}")
    expect(chart.bars[0]).toHaveFocus()
    await chart.user.tab()
    expect(chart.group).not.toContainElement(
      document.activeElement as HTMLElement
    )
    expect(screen.queryByRole("tooltip")).not.toBeInTheDocument()
  })
})
