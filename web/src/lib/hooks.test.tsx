import { act, render, renderHook, screen } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { ApiError } from "@/api/errors"

import { useCoarsePointer } from "./coarse-pointer"
import { useDocumentTitle } from "./document-title"
import { useAfterMainQuery, type MainQueryState } from "./use-after-main-query"
import { useDebouncedValue } from "./use-debounced-value"
import { useElementSize } from "./use-element-size"
import { useNarrow } from "./use-narrow"
import { usePageCursors } from "./use-page-cursors"
import { useSpecValidator } from "./use-spec-validator"
import { useMeasuredWidth } from "./use-measured-width"

afterEach(() => {
  vi.useRealTimers()
  vi.restoreAllMocks()
})

describe("useDebouncedValue", () => {
  beforeEach(() => {
    vi.useFakeTimers()
  })

  it("settles on the latest value once its key stays still for the delay", () => {
    const { result, rerender } = renderHook(
      ({ value, key }) => useDebouncedValue(value, key, 200),
      { initialProps: { value: "a", key: "a" } }
    )
    rerender({ value: "ab", key: "ab" })
    act(() => {
      vi.advanceTimersByTime(100)
    })
    rerender({ value: "abc", key: "abc" })
    act(() => {
      vi.advanceTimersByTime(150)
    })
    expect(result.current).toBe("a")
    act(() => {
      vi.advanceTimersByTime(50)
    })
    expect(result.current).toBe("abc")
  })
})

describe("usePageCursors", () => {
  it("remembers the cursor of each next page within a scope", () => {
    const { result, rerender } = renderHook(
      ({ scope }) => usePageCursors(scope, false),
      { initialProps: { scope: "q1" } }
    )
    expect(result.current.reachable(1)).toBe(true)
    expect(result.current.reachable(2)).toBe(false)
    act(() => result.current.remember(1, "c2"))
    act(() => result.current.remember(1, "c2"))
    act(() => result.current.remember(2, undefined))
    expect(result.current.cursorFor(2)).toBe("c2")
    expect(result.current.reachable(2)).toBe(true)
    rerender({ scope: "q2" })
    expect(result.current.cursorFor(2)).toBeUndefined()
  })

  it("reaches every page of a store that pages by offset", () => {
    const { result } = renderHook(() => usePageCursors("q", true))
    expect(result.current.reachable(9)).toBe(true)
  })
})

describe("useAfterMainQuery", () => {
  const waiting: MainQueryState = {
    isSuccess: false,
    isError: false,
    isPlaceholderData: false,
    error: null,
  }
  const timeout = new ApiError(504, "query_timeout", "slow")

  it("waits for the main query, then stays ready within the scope", () => {
    const { result, rerender } = renderHook(
      ({ main, scope }) => useAfterMainQuery(main, scope),
      { initialProps: { main: waiting, scope: "a" } }
    )
    expect(result.current).toEqual({ ready: false, slow: false })
    rerender({
      main: { ...waiting, isSuccess: true, isPlaceholderData: true },
      scope: "a",
    })
    expect(result.current.ready).toBe(false)
    rerender({ main: { ...waiting, isSuccess: true }, scope: "a" })
    expect(result.current.ready).toBe(true)
    rerender({ main: waiting, scope: "a" })
    expect(result.current.ready).toBe(true)
    rerender({ main: waiting, scope: "b" })
    expect(result.current.ready).toBe(false)
  })

  it("starts after a failure but reports a timed out main query as slow", () => {
    const { result, rerender } = renderHook(
      ({ main }: { main: MainQueryState }) => useAfterMainQuery(main, "a"),
      { initialProps: { main: { ...waiting, isError: true, error: timeout } } }
    )
    expect(result.current).toEqual({ ready: false, slow: true })
    rerender({
      main: {
        ...waiting,
        isError: true,
        error: new ApiError(500, "internal", "x"),
      },
    })
    expect(result.current).toEqual({ ready: true, slow: false })
  })
})

function mockMedia(matches: boolean) {
  const listeners = new Set<() => void>()
  const media = {
    matches,
    addEventListener: (_: string, listener: () => void) =>
      listeners.add(listener),
    removeEventListener: (_: string, listener: () => void) =>
      listeners.delete(listener),
  }
  vi.spyOn(window, "matchMedia").mockImplementation(
    () => media as unknown as MediaQueryList
  )
  return {
    set(next: boolean) {
      media.matches = next
      for (const listener of listeners) listener()
    },
  }
}

describe("media hooks", () => {
  it.each([
    ["useNarrow", useNarrow],
    ["useCoarsePointer", useCoarsePointer],
  ])("%s follows its media query", (_, hook) => {
    const media = mockMedia(false)
    const { result } = renderHook(() => hook())
    expect(result.current).toBe(false)
    act(() => media.set(true))
    expect(result.current).toBe(true)
  })
})

describe("useDocumentTitle", () => {
  it("sets the title and restores the previous one", () => {
    document.title = "Before"
    const { unmount } = renderHook(() => useDocumentTitle("Users"))
    expect(document.title).toBe("Users")
    unmount()
    expect(document.title).toBe("Before")
  })
})

describe("useElementSize", () => {
  it("measures its element and follows resizes", () => {
    let observed: ResizeObserverCallback = () => {}
    const disconnect = vi.fn()
    vi.stubGlobal(
      "ResizeObserver",
      class {
        constructor(callback: ResizeObserverCallback) {
          observed = callback
        }
        observe() {}
        disconnect = disconnect
      }
    )
    vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockReturnValue({
      width: 100.7,
      height: 40.2,
    } as DOMRect)
    function Sized() {
      const { ref, width, height, size } = useElementSize<HTMLDivElement>()
      return (
        <div ref={ref}>{size === null ? "none" : `${width}x${height}`}</div>
      )
    }
    const { unmount } = render(<Sized />)
    expect(screen.getByText("100x40")).toBeInTheDocument()
    act(() =>
      observed(
        [{ contentRect: { width: 300.9, height: 20 } } as ResizeObserverEntry],
        {} as ResizeObserver
      )
    )
    expect(screen.getByText("300x20")).toBeInTheDocument()
    act(() => observed([], {} as ResizeObserver))
    unmount()
    expect(disconnect).toHaveBeenCalled()
    vi.unstubAllGlobals()
  })
})

describe("useMeasuredWidth", () => {
  it("mounts with its element's width and rounds each resize", () => {
    let observed: ResizeObserverCallback = () => {}
    const disconnect = vi.fn()
    vi.stubGlobal(
      "ResizeObserver",
      class {
        constructor(callback: ResizeObserverCallback) {
          observed = callback
        }
        observe() {}
        disconnect = disconnect
      }
    )
    vi.spyOn(HTMLElement.prototype, "clientWidth", "get").mockReturnValue(640)
    function Wide() {
      const { containerRef, width, mounted } = useMeasuredWidth()
      return <div ref={containerRef}>{mounted ? width : "unmeasured"}</div>
    }
    const { unmount } = render(<Wide />)
    expect(screen.getByText("640")).toBeInTheDocument()
    act(() =>
      observed(
        [{ contentRect: { width: 300.6 } } as ResizeObserverEntry],
        {} as ResizeObserver
      )
    )
    expect(screen.getByText("301")).toBeInTheDocument()
    act(() => observed([], {} as ResizeObserver))
    unmount()
    expect(disconnect).toHaveBeenCalled()
    vi.unstubAllGlobals()
  })
})

describe("useSpecValidator", () => {
  it("loads the validator once and hands it to later callers at once", async () => {
    const first = renderHook(() => useSpecValidator())
    expect(first.result.current).toBeUndefined()
    await vi.waitFor(
      () => expect(first.result.current).toBeTypeOf("function"),
      { timeout: 10_000 }
    )
    const second = renderHook(() => useSpecValidator())
    expect(second.result.current).toBe(first.result.current)
  })
})
