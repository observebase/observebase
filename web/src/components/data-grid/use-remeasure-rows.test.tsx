import { act, renderHook } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { remeasureSettleMs, useRemeasureRows } from "./use-remeasure-rows"

function apiRef(destroyed = false) {
  const resetRowHeights = vi.fn()
  return {
    resetRowHeights,
    ref: { current: { resetRowHeights, isDestroyed: () => destroyed } },
  }
}

beforeEach(() => {
  vi.useFakeTimers()
})

afterEach(() => {
  vi.useRealTimers()
})

describe("useRemeasureRows", () => {
  it("measures the rows once after the data settles", () => {
    const { ref, resetRowHeights } = apiRef()
    const element = { current: document.createElement("div") }
    const { result } = renderHook(() => useRemeasureRows(element, ref, true))
    act(() => {
      result.current()
      result.current()
    })
    expect(resetRowHeights).not.toHaveBeenCalled()
    act(() => {
      vi.advanceTimersByTime(remeasureSettleMs)
    })
    expect(resetRowHeights).toHaveBeenCalledOnce()
  })

  it("does nothing while inactive", () => {
    const { ref, resetRowHeights } = apiRef()
    const element = { current: document.createElement("div") }
    const { result } = renderHook(() => useRemeasureRows(element, ref, false))
    act(() => {
      result.current()
      vi.advanceTimersByTime(remeasureSettleMs * 2)
    })
    expect(resetRowHeights).not.toHaveBeenCalled()
  })

  it("leaves a destroyed grid alone", () => {
    const { ref, resetRowHeights } = apiRef(true)
    const element = { current: document.createElement("div") }
    const { result } = renderHook(() => useRemeasureRows(element, ref, true))
    act(() => {
      result.current()
      vi.advanceTimersByTime(remeasureSettleMs)
    })
    expect(resetRowHeights).not.toHaveBeenCalled()
  })
})
