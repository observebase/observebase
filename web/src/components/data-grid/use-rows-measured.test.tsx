import { act, renderHook } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { measuredGiveUpMs, useRowsMeasured } from "./use-rows-measured"

function define(element: HTMLElement, height: number) {
  Object.defineProperty(element, "offsetHeight", {
    configurable: true,
    get: () => height,
  })
}

function gridWith(
  rowHeight: number,
  cellHeight: number,
  rendered = true,
  contentHeight = 0
) {
  const root = document.createElement("div")
  const row = document.createElement("div")
  row.className = "ag-row"
  define(row, rowHeight)
  const cell = document.createElement("div")
  cell.className = "ag-cell ag-cell-auto-height"
  define(cell, cellHeight)
  const wrapper = document.createElement("div")
  wrapper.className = "ag-cell-wrapper"
  const value = document.createElement("span")
  value.className = "ag-cell-value"
  const content = document.createElement("div")
  define(content, contentHeight)
  if (rendered) value.append(content)
  wrapper.append(value)
  cell.append(wrapper)
  row.append(cell)
  root.append(row)
  return { root, row, content }
}

const observers = new Set<FakeResizeObserver>()

class FakeResizeObserver {
  watched = new Set<Element>()
  private changed: () => void
  constructor(changed: () => void) {
    this.changed = changed
    observers.add(this)
  }
  observe(element: Element) {
    this.watched.add(element)
  }
  unobserve(element: Element) {
    this.watched.delete(element)
  }
  disconnect() {
    this.watched.clear()
  }
  resized(element: Element) {
    if (this.watched.has(element)) this.changed()
  }
}

function resize(element: Element) {
  act(() => {
    for (const observer of observers) observer.resized(element)
  })
}

beforeEach(() => {
  vi.useFakeTimers()
  vi.stubGlobal("ResizeObserver", FakeResizeObserver)
})

afterEach(() => {
  observers.clear()
  vi.unstubAllGlobals()
  vi.useRealTimers()
})

describe("useRowsMeasured", () => {
  it("holds the grid back until every row is as tall as its content", () => {
    const { root, row } = gridWith(40, 90)
    const ref = { current: root }
    const { result } = renderHook(() => useRowsMeasured(ref, true))
    expect(result.current).toBe(false)
    resize(row)
    expect(result.current).toBe(false)
    define(row, 91)
    resize(row)
    expect(result.current).toBe(true)
  })

  it("holds the grid back while content overflows a cell that still fills the row", () => {
    const { root, row } = gridWith(40, 40, true, 90)
    const ref = { current: root }
    const { result } = renderHook(() => useRowsMeasured(ref, true))
    resize(row)
    expect(result.current).toBe(false)
    define(row, 90)
    resize(row)
    expect(result.current).toBe(true)
  })

  it("shows the grid when content only sticks out of its cell by a pixel or two", () => {
    const { root, content } = gridWith(54, 54, true, 54)
    Object.defineProperty(content, "scrollHeight", { value: 56 })
    Object.defineProperty(content.parentElement, "scrollHeight", { value: 56 })
    const ref = { current: root }
    const { result } = renderHook(() => useRowsMeasured(ref, true))
    resize(content)
    expect(result.current).toBe(true)
  })

  it("waits for a cell to render its content", async () => {
    const { root, row } = gridWith(40, 0, false)
    const ref = { current: root }
    const { result } = renderHook(() => useRowsMeasured(ref, true))
    resize(row)
    expect(result.current).toBe(false)
    const late = document.createElement("div")
    await act(async () => {
      root.querySelector(".ag-cell-value")?.append(late)
      await Promise.resolve()
    })
    resize(late)
    expect(result.current).toBe(true)
  })

  it("shows the grid after giving up so it cannot stay hidden", () => {
    const { root } = gridWith(40, 90)
    const ref = { current: root }
    const { result } = renderHook(() => useRowsMeasured(ref, true))
    act(() => {
      vi.advanceTimersByTime(measuredGiveUpMs)
    })
    expect(result.current).toBe(true)
  })

  it("hides again when the rows go away and come back", () => {
    const { root, row } = gridWith(40, 40)
    const ref = { current: root }
    const { result, rerender } = renderHook(
      ({ active }) => useRowsMeasured(ref, active),
      { initialProps: { active: true } }
    )
    resize(row)
    expect(result.current).toBe(true)
    rerender({ active: false })
    expect(result.current).toBe(true)
    rerender({ active: true })
    expect(result.current).toBe(false)
  })

  it("never hides a grid that does not size rows to content", () => {
    const { root } = gridWith(40, 90)
    const ref = { current: root }
    const { result } = renderHook(() => useRowsMeasured(ref, false))
    expect(result.current).toBe(true)
  })
})
