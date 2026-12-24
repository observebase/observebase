import { act, renderHook } from "@testing-library/react"
import { beforeEach, describe, expect, it } from "vitest"

import {
  isSelectionKey,
  useSelectedPanel,
  nextSelection,
  useSelectionStore,
  type SelectionKey,
} from "./selection-store"

describe("panel selection", () => {
  beforeEach(() => {
    useSelectionStore.setState({ dashboardId: null, panelId: null })
  })

  it("selects a panel and clears it once", () => {
    const { select, clear } = useSelectionStore.getState()
    clear()
    const empty = useSelectionStore.getState()
    clear()
    expect(useSelectionStore.getState()).toBe(empty)
    select("d1", "p1")
    expect(useSelectionStore.getState()).toMatchObject({
      dashboardId: "d1",
      panelId: "p1",
    })
    clear()
    expect(useSelectionStore.getState()).toMatchObject({
      dashboardId: null,
      panelId: null,
    })
  })

  it("shows the selected panel only on its own dashboard", () => {
    const { result } = renderHook(() => ({
      here: useSelectedPanel("d1"),
      there: useSelectedPanel("d2"),
    }))
    expect(result.current).toEqual({ here: null, there: null })
    act(() => {
      useSelectionStore.getState().select("d1", "p1")
    })
    expect(result.current).toEqual({ here: "p1", there: null })
  })

  it.each([
    ["ArrowDown", true],
    ["ArrowUp", true],
    ["Home", true],
    ["End", true],
    ["ArrowLeft", false],
  ])("treats %s as a selection key: %s", (key, expected) => {
    expect(isSelectionKey(key)).toBe(expected)
  })

  const order = ["a", "b", "c"]

  it.each<[string | null, SelectionKey, string]>([
    [null, "ArrowDown", "a"],
    ["gone", "End", "a"],
    ["b", "Home", "a"],
    ["a", "End", "c"],
    ["a", "ArrowDown", "b"],
    ["c", "ArrowDown", "c"],
    ["b", "ArrowUp", "a"],
    ["a", "ArrowUp", "a"],
  ])("moves from %s with %s to %s", (current, key, next) => {
    expect(nextSelection(order, current, key)).toBe(next)
  })

  it("selects nothing on a dashboard without panels", () => {
    expect(nextSelection([], "a", "Home")).toBeNull()
  })
})
