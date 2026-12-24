import { afterEach, describe, expect, it, jest } from "bun:test"
import { McpHttpError } from "../src/mcp/errors"
import { ToolError } from "../src/protocol"
import { finishRetry, retryWithin, startRetry } from "../src/retry"

afterEach(() => {
  jest.useRealTimers()
})

const busy = () => new McpHttpError(503, "busy")

function failing(errors: Error[], value = "ok") {
  const signals: AbortSignal[] = []
  const attempt = (signal: AbortSignal) => {
    signals.push(signal)
    const error = errors.shift()
    return error === undefined ? Promise.resolve(value) : Promise.reject(error)
  }
  return { attempt, signals }
}

describe("retryWithin", () => {
  it("retries a retryable failure once per listed wait", async () => {
    const { attempt, signals } = failing([busy(), busy()])
    await expect(
      retryWithin(attempt, new AbortController().signal, {
        waitsMs: [0, 0],
        budgetMs: 60_000,
      })
    ).resolves.toBe("ok")
    expect(signals).toHaveLength(3)
  })

  it.each([
    ["out of waits", [busy(), busy()], [0]],
    ["a failure it cannot retry", [new ToolError("conflict", "x")], [0, 0]],
  ])("gives up %s", async (_name, errors, waitsMs) => {
    const first = errors[errors.length - 1]
    const { attempt } = failing([...errors])
    await expect(
      retryWithin(attempt, new AbortController().signal, {
        waitsMs,
        budgetMs: 60_000,
      })
    ).rejects.toBe(first)
  })

  it("gives up when the next wait would pass the budget", async () => {
    const error = busy()
    const { attempt, signals } = failing([error])
    await expect(
      retryWithin(attempt, new AbortController().signal, {
        waitsMs: [10_000],
        budgetMs: 5_000,
      })
    ).rejects.toBe(error)
    expect(signals).toHaveLength(1)
  })

  it("stops waiting when the caller aborts and gives up after that try", async () => {
    jest.useFakeTimers()
    const controller = new AbortController()
    const last = busy()
    const { attempt, signals } = failing([busy(), last])
    const done = retryWithin(attempt, controller.signal, {
      waitsMs: [30_000, 30_000],
      budgetMs: Infinity,
    })
    await Promise.resolve()
    controller.abort()
    await expect(done).rejects.toBe(last)
    expect(signals).toHaveLength(2)
    expect(signals[1]).toBe(controller.signal)
  })

  it("waits the listed time between tries", async () => {
    jest.useFakeTimers()
    const { attempt, signals } = failing([busy()])
    const done = retryWithin(attempt, new AbortController().signal, {
      waitsMs: [250],
      budgetMs: Infinity,
    })
    await Promise.resolve()
    expect(signals).toHaveLength(1)
    jest.advanceTimersByTime(250)
    await expect(done).resolves.toBe("ok")
    expect(signals).toHaveLength(2)
  })

  it("bounds each try by the remaining budget", async () => {
    const outer = new AbortController()
    const { attempt, signals } = failing([])
    await retryWithin(attempt, outer.signal, { waitsMs: [], budgetMs: 1_000 })
    expect(signals[0]).not.toBe(outer.signal)
    outer.abort()
    expect(signals[0]?.aborted).toBe(true)
  })

  it("keeps the start and finish policies within a minute or so", () => {
    expect(startRetry.waitsMs.reduce((a, b) => a + b, 0)).toBeLessThan(
      startRetry.budgetMs
    )
    expect(finishRetry.waitsMs.reduce((a, b) => a + b, 0)).toBeLessThan(
      finishRetry.budgetMs
    )
  })
})
