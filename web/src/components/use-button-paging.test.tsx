import { act, renderHook } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { useButtonPaging } from "./use-button-paging"

describe("useButtonPaging", () => {
  it("starts on the first page at 50 rows", () => {
    const { result } = renderHook(() => useButtonPaging())
    expect(result.current.page).toBe(1)
    expect(result.current.pageSize).toBe(50)
  })

  it("moves to a page and keeps the size", () => {
    const { result } = renderHook(() => useButtonPaging())
    act(() => result.current.navigation.onPageSize(100))
    act(() => result.current.navigation.onPage(3))
    expect(result.current.page).toBe(3)
    expect(result.current.pageSize).toBe(100)
  })

  it("returns to the first page when the size changes", () => {
    const { result } = renderHook(() => useButtonPaging())
    act(() => result.current.navigation.onPage(4))
    act(() => result.current.navigation.onPageSize(250))
    expect(result.current.page).toBe(1)
    expect(result.current.pageSize).toBe(250)
  })
})
