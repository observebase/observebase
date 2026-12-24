import { act, renderHook } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { useActivityStore } from "@/activity/activity-store"

import { validateDashboardSearch } from "./search"
import { usePaneAside } from "./use-pane-aside"

const arranging = { arranging: true, setsAside: true }
const idle = { arranging: false, setsAside: false }

type Props = { tab?: string; state: typeof idle }

function follow() {
  const initialProps: Props = { state: idle }
  return renderHook(
    ({ tab, state }: Props) =>
      usePaneAside(validateDashboardSearch({ tab }), state),
    { initialProps }
  )
}

describe("usePaneAside", () => {
  it("sets the pane aside while a panel is arranged and brings it back after", () => {
    const { result, rerender } = follow()
    expect(result.current).toBe(false)
    rerender({ state: arranging })
    expect(result.current).toBe(true)
    rerender({ state: { arranging: true, setsAside: false } })
    expect(result.current).toBe(true)
    rerender({ state: idle })
    expect(result.current).toBe(false)
  })

  it("keeps a pane the user opens again while arranging", () => {
    const { result, rerender } = follow()
    rerender({ state: arranging })
    act(() => useActivityStore.getState().setOpen(true))
    expect(result.current).toBe(false)
    rerender({ state: arranging })
    expect(result.current).toBe(false)
  })

  it("keeps a pane the address turns to while arranging", () => {
    const { result, rerender } = follow()
    rerender({ state: arranging })
    rerender({ state: arranging, tab: "discussion" })
    expect(result.current).toBe(false)
  })
})
