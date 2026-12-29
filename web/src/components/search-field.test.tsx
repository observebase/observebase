import { act, fireEvent, render, screen } from "@testing-library/react"
import { afterEach, beforeEach, expect, test, vi } from "vitest"

import { SearchField } from "./search-field"

beforeEach(() => {
  vi.useFakeTimers()
})

afterEach(() => {
  vi.useRealTimers()
})

test("commits on time through the newest handler when the parent renders again", () => {
  const first = vi.fn()
  const newest = vi.fn()
  const { rerender } = render(
    <SearchField label="Search" value={undefined} onCommit={first} />
  )
  fireEvent.change(screen.getByRole("searchbox", { name: "Search" }), {
    target: { value: "checkout" },
  })
  act(() => {
    vi.advanceTimersByTime(200)
  })
  rerender(<SearchField label="Search" value={undefined} onCommit={newest} />)
  act(() => {
    vi.advanceTimersByTime(100)
  })
  expect(newest).toHaveBeenCalledExactlyOnceWith("checkout")
  expect(first).not.toHaveBeenCalled()
})
