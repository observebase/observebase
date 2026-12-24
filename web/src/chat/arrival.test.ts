import { renderHook } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { useArrival, watchRun } from "./arrival"

describe("useArrival", () => {
  it("does not mark an answer that was already finished at first render", () => {
    const { result } = renderHook(() => useArrival("r-old", false))
    expect(result.current).toBe(false)
  })

  it("marks an answer whose run it saw working and then finish", () => {
    const { result, rerender } = renderHook(
      ({ working }) => useArrival("r-same", working),
      { initialProps: { working: true } }
    )
    expect(result.current).toBe(false)
    rerender({ working: false })
    expect(result.current).toBe(true)
  })

  it("marks a new row for a run another row watched, once", () => {
    watchRun("r-moved")
    const first = renderHook(() => useArrival("r-moved", false))
    expect(first.result.current).toBe(true)
    const again = renderHook(() => useArrival("r-moved", false))
    expect(again.result.current).toBe(false)
  })
})
