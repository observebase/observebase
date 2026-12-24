import { fireEvent, render, screen } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import type { Zoom } from "@/traces/minimap"

import { DragSelection, useZoomDrag } from "./traces-panel"

function Ruler({
  zoom = { start: 0, end: 1 },
  onZoom,
}: {
  zoom?: Zoom
  onZoom?: (zoom: Zoom) => void
}) {
  const { handlers, selection } = useZoomDrag(zoom, onZoom)
  return (
    <div data-testid="ruler" {...handlers}>
      <DragSelection selection={selection} />
    </div>
  )
}

function ruler() {
  return screen.getByTestId("ruler")
}

function band() {
  return ruler().querySelector<HTMLElement>("[aria-hidden]")
}

let captured = false
let rect = new DOMRect(100, 0, 400, 20)

beforeEach(() => {
  captured = false
  rect = new DOMRect(100, 0, 400, 20)
  vi.spyOn(Element.prototype, "getBoundingClientRect").mockImplementation(
    () => rect
  )
  vi.spyOn(Element.prototype, "setPointerCapture").mockImplementation(() => {
    captured = true
  })
  vi.spyOn(Element.prototype, "hasPointerCapture").mockImplementation(
    () => captured
  )
  vi.spyOn(Element.prototype, "releasePointerCapture").mockImplementation(
    () => {
      captured = false
    }
  )
})

afterEach(() => {
  vi.restoreAllMocks()
})

describe("zoom drag", () => {
  it("zooms to the dragged window and shows it while dragging", () => {
    const onZoom = vi.fn()
    render(<Ruler zoom={{ start: 0, end: 0.5 }} onZoom={onZoom} />)
    fireEvent.pointerDown(ruler(), { clientX: 300, button: 0, pointerId: 1 })
    fireEvent.pointerMove(ruler(), { clientX: 200, pointerId: 1 })
    expect(band()).toHaveStyle({ left: "25%", width: "25%" })
    fireEvent.pointerUp(ruler(), { clientX: 200, pointerId: 1 })
    expect(onZoom).toHaveBeenCalledWith({ start: 0.125, end: 0.25 })
    expect(band()).toBeNull()
    expect(captured).toBe(false)
  })

  it("does not zoom on a click", () => {
    const onZoom = vi.fn()
    render(<Ruler onZoom={onZoom} />)
    fireEvent.pointerDown(ruler(), { clientX: 300, button: 0, pointerId: 1 })
    captured = false
    fireEvent.pointerUp(ruler(), { clientX: 300, pointerId: 1 })
    expect(onZoom).not.toHaveBeenCalled()
  })

  it("ignores buttons other than the main one and moves without a drag", () => {
    const onZoom = vi.fn()
    render(<Ruler onZoom={onZoom} />)
    fireEvent.pointerDown(ruler(), { clientX: 300, button: 2, pointerId: 1 })
    fireEvent.pointerMove(ruler(), { clientX: 400, pointerId: 1 })
    fireEvent.pointerUp(ruler(), { clientX: 400, pointerId: 1 })
    expect(band()).toBeNull()
    expect(onZoom).not.toHaveBeenCalled()
  })

  it.each([
    ["Escape", null],
    ["Shift", "drawn"],
  ])("handles %s during a drag", (key, after) => {
    render(<Ruler onZoom={vi.fn()} />)
    fireEvent.pointerDown(ruler(), { clientX: 150, button: 0, pointerId: 1 })
    fireEvent.pointerMove(ruler(), { clientX: 350, pointerId: 1 })
    fireEvent.keyDown(window, { key })
    expect(band() === null ? null : "drawn").toBe(after)
  })

  it("drops a cancelled drag", () => {
    const onZoom = vi.fn()
    render(<Ruler onZoom={onZoom} />)
    fireEvent.pointerDown(ruler(), { clientX: 150, button: 0, pointerId: 1 })
    fireEvent.pointerCancel(ruler(), { pointerId: 1 })
    expect(band()).toBeNull()
    expect(captured).toBe(false)
    fireEvent.pointerUp(ruler(), { clientX: 350, pointerId: 1 })
    expect(onZoom).not.toHaveBeenCalled()
  })

  it("draws no window over a ruler without width", () => {
    rect = new DOMRect(0, 0, 0, 20)
    render(<Ruler onZoom={vi.fn()} />)
    fireEvent.pointerDown(ruler(), { clientX: 0, button: 0, pointerId: 1 })
    expect(band()).toBeNull()
  })

  it("takes no pointer input without a zoom handler", () => {
    render(<Ruler />)
    fireEvent.pointerDown(ruler(), { clientX: 150, button: 0, pointerId: 1 })
    expect(band()).toBeNull()
  })
})
