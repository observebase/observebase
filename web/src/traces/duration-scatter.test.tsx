import { useState } from "react"
import { fireEvent, screen, waitFor } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { renderWithProviders } from "@/test/render"

import { DurationScatter } from "./duration-scatter"
import type { Selection } from "./scatter"
import type { TraceRow } from "./trace-rows"

const start = Date.parse("2026-12-01T10:00:00Z")
const minute = 60_000

function trace(traceId: string, minutes: number, durationMs: number): TraceRow {
  return {
    traceId,
    start: start + minutes * minute,
    service: "api",
    span: `GET /${traceId}`,
    durationMs,
    spans: 3,
    errors: 0,
  }
}

const rows = [trace("aa", 10, 20), trace("bb", 50, 1000)]
const picked: Selection = {
  from: start + 20 * minute,
  to: start + 40 * minute,
  minMs: 100,
  maxMs: null,
}

async function chart(initial: Selection | null = null) {
  const seen: { selection: Selection | null } = { selection: initial }
  function Chart() {
    const [selection, setSelection] = useState(initial)
    seen.selection = selection
    return (
      <DurationScatter
        rows={rows}
        range={{ from: "now-1h", to: "now" }}
        window={{ start, end: start + 60 * minute }}
        datasourceUid="tempo"
        highlighted={null}
        onHighlight={() => {}}
        p95Ms={null}
        p95Label=""
        selection={selection}
        onSelectionChange={setSelection}
        selectedCount={1}
      />
    )
  }
  const app = renderWithProviders(<Chart />, {
    route: { path: "$", url: "/traces/tempo" },
  })
  const plot = (await screen.findByRole("img")).parentElement as HTMLElement
  const at = (x: number, y: number) => ({ clientX: x, clientY: y, button: 0 })
  return {
    ...app,
    plot,
    seen,
    drag: (from: [number, number], to: [number, number]) => {
      fireEvent.pointerDown(plot, at(...from))
      fireEvent.pointerMove(plot, at(...to))
      fireEvent.pointerUp(plot, at(...to))
      fireEvent.click(plot, at(...to))
    },
    at,
  }
}

beforeEach(() => {
  vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockReturnValue(
    new DOMRect(0, 0, 600, 160)
  )
  Object.assign(HTMLElement.prototype, {
    setPointerCapture: () => {},
    hasPointerCapture: () => false,
    releasePointerCapture: () => {},
  })
})

afterEach(() => {
  vi.restoreAllMocks()
})

describe("selecting traces on the duration chart", () => {
  it("selects the time and durations inside a drag, whichever way it goes", async () => {
    const { drag, seen } = await chart()
    drag([400, 100], [200, 40])
    expect(seen.selection).toMatchObject({
      from: start + 20 * minute,
      to: start + 40 * minute,
    })
    const { minMs = 0, maxMs = null } = seen.selection ?? {}
    expect(maxMs).toBeGreaterThan(minMs)
    expect(screen.getByRole("img")).toHaveAccessibleName(
      /1 of them are selected$/
    )
  })

  it("has no upper duration when the drag reaches the top", async () => {
    const { drag, seen } = await chart()
    drag([200, 100], [400, -30])
    expect(seen.selection).toMatchObject({ maxMs: null })
  })

  it("keeps the selection when a drag is dropped with Escape", async () => {
    const { plot, at, seen } = await chart(picked)
    fireEvent.pointerDown(plot, at(100, 100))
    fireEvent.pointerMove(plot, at(300, 20))
    fireEvent.keyDown(window, { key: "Escape" })
    fireEvent.pointerUp(plot, at(300, 20))
    expect(seen.selection).toEqual(picked)
  })

  it("is cleared by a click on the empty chart or the button", async () => {
    const first = await chart(picked)
    fireEvent.click(first.plot)
    expect(first.seen.selection).toBeNull()
    first.unmount()
    const second = await chart(picked)
    await second.user.click(
      screen.getByRole("button", { name: "Clear the selection" })
    )
    expect(second.seen.selection).toBeNull()
  })

  it("moves each edge from the keyboard and never past another", async () => {
    const { user, seen } = await chart(picked)
    screen.getByRole("button", { name: /^Move the selection start/ }).focus()
    await user.keyboard("{ArrowLeft}")
    const { from = 0 } = seen.selection ?? {}
    expect(from).toBeLessThan(picked.from)
    await user.keyboard("{ArrowUp}")
    expect(seen.selection?.from).toBe(from)
    await user.keyboard("{ArrowRight>80/}")
    expect(seen.selection?.from).toBe(picked.to)
    screen.getByRole("button", { name: /^Move the duration floor/ }).focus()
    await user.keyboard("{ArrowUp}")
    expect(seen.selection?.minMs).toBeGreaterThan(100)
    expect(seen.selection?.to).toBe(picked.to)
  })
})

describe("opening a trace from the duration chart", () => {
  it("opens it on a click and leaves a modified click to the browser", async () => {
    const { router } = await chart()
    const point = screen.getByRole("link", { name: /GET \/bb/ })
    const allowed = fireEvent.click(point, { button: 0, metaKey: true })
    expect(allowed).toBe(true)
    expect(router?.state.location.pathname).toBe("/traces/tempo")
    fireEvent.click(point, { button: 0 })
    await waitFor(() => expect(router?.state.location.pathname).toBe("/t/bb"))
    expect(router?.state.location.search).toMatchObject({ from: "now-1h" })
  })

  it("does not open the trace a drag ends on", async () => {
    const { plot, at, router } = await chart()
    const point = screen.getByRole("link", { name: /GET \/aa/ })
    fireEvent.pointerDown(plot, at(300, 100))
    fireEvent.pointerMove(plot, at(100, 40))
    fireEvent.pointerUp(point, at(100, 40))
    fireEvent.click(point, at(100, 40))
    await Promise.resolve()
    expect(router?.state.location.pathname).toBe("/traces/tempo")
  })
})
