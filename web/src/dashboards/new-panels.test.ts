import { renderHook } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { useFreshPanels } from "./new-panels"

const specOf = (...ids: string[]) => ({
  panels: ids.map((id) => ({ id, type: "stat" as const })),
})

function follow(quiet = false) {
  return renderHook(
    ({ version, ids }: { version: number; ids: string[] }) =>
      useFreshPanels(version, specOf(...ids), quiet),
    { initialProps: { version: 1, ids: ["a"] } }
  )
}

describe("useFreshPanels", () => {
  it("names only the panels a newer version added", () => {
    const { result, rerender } = follow()
    expect([...result.current]).toEqual([])
    rerender({ version: 2, ids: ["a", "b"] })
    expect([...result.current]).toEqual(["b"])
    rerender({ version: 3, ids: ["a", "b"] })
    expect([...result.current]).toEqual([])
  })

  it("keeps the same set while the version stays", () => {
    const { result, rerender } = follow()
    rerender({ version: 2, ids: ["a", "b"] })
    const fresh = result.current
    rerender({ version: 2, ids: ["a", "b"] })
    expect(result.current).toBe(fresh)
  })

  it("names none while quiet or when an older version is opened", () => {
    const quiet = follow(true)
    quiet.rerender({ version: 2, ids: ["a", "b"] })
    expect([...quiet.result.current]).toEqual([])

    const back = follow()
    back.rerender({ version: 0, ids: ["a", "b"] })
    expect([...back.result.current]).toEqual([])
  })
})
