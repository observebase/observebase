import { afterEach, describe, expect, it, jest } from "bun:test"
import { exitCodes, shutdownOutcome } from "../src/shutdown"
import { version } from "../src/version"

afterEach(() => {
  jest.useRealTimers()
})

describe("shutdown", () => {
  it("drains when the work ends before the grace time", async () => {
    jest.useFakeTimers()
    const controller = new AbortController()
    let finish = () => {}
    const work = new Promise<void>((resolve) => {
      finish = resolve
    })
    const outcome = shutdownOutcome(work, controller.signal, 5_000)
    controller.abort()
    jest.advanceTimersByTime(4_999)
    finish()
    expect(await outcome).toBe("drained")
    expect(exitCodes.drained).toBe(0)
  })

  it("is forced when the work outlasts the grace time after the stop", async () => {
    jest.useFakeTimers()
    const controller = new AbortController()
    const outcome = shutdownOutcome(
      new Promise<void>(() => {}),
      controller.signal,
      5_000
    )
    controller.abort()
    jest.advanceTimersByTime(5_000)
    expect(await outcome).toBe("forced")
    expect(exitCodes.forced).toBe(124)
  })

  it("passes on a failure of the work", async () => {
    await expect(
      shutdownOutcome(
        Promise.reject(new Error("crashed")),
        new AbortController().signal,
        1
      )
    ).rejects.toThrow("crashed")
  })

  it("names the development build", () => {
    expect(version).toBe("dev")
  })
})
