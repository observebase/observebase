import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { throttle } from "./throttle"

beforeEach(() => {
  vi.useFakeTimers()
})

afterEach(() => {
  vi.useRealTimers()
})

describe("throttle", () => {
  it("runs at once, then at most once per wait", () => {
    const run = vi.fn()
    const throttled = throttle(run, 100)
    throttled.call()
    expect(run).toHaveBeenCalledTimes(1)
    throttled.call()
    throttled.call()
    expect(run).toHaveBeenCalledTimes(1)
    vi.advanceTimersByTime(100)
    expect(run).toHaveBeenCalledTimes(2)
    vi.advanceTimersByTime(150)
    throttled.call()
    expect(run).toHaveBeenCalledTimes(3)
  })

  it("drops a pending run when cancelled", () => {
    const run = vi.fn()
    const throttled = throttle(run, 100)
    throttled.call()
    throttled.call()
    throttled.cancel()
    vi.advanceTimersByTime(200)
    expect(run).toHaveBeenCalledTimes(1)
  })
})
