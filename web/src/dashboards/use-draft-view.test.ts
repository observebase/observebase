import { act, renderHook } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { useDraftView } from "./use-draft-view"

describe("useDraftView", () => {
  it("shows the draft first and again after the agent saves into it", () => {
    const { result, rerender } = renderHook(
      ({ saves }: { saves: number }) => useDraftView({ run_id: "run1", saves }),
      { initialProps: { saves: 1 } }
    )
    expect(result.current[0]).toBe("unsaved")
    act(() => result.current[1]("saved"))
    expect(result.current[0]).toBe("saved")
    rerender({ saves: 2 })
    expect(result.current[0]).toBe("unsaved")
  })
})
