import { describe, expect, it, vi } from "vitest"

import { closeWhileCached } from "./page-cache"

function pageshow(persisted: boolean) {
  const event = new Event("pageshow")
  Object.defineProperty(event, "persisted", { value: persisted })
  window.dispatchEvent(event)
}

describe("closeWhileCached", () => {
  it("closes on pagehide and reopens only when the page comes back from the cache", () => {
    const close = vi.fn()
    const reopen = vi.fn()
    const stop = closeWhileCached(close, reopen)
    window.dispatchEvent(new Event("pagehide"))
    pageshow(false)
    expect(reopen).not.toHaveBeenCalled()
    pageshow(true)
    expect(close).toHaveBeenCalledOnce()
    expect(reopen).toHaveBeenCalledOnce()
    stop()
    window.dispatchEvent(new Event("pagehide"))
    expect(close).toHaveBeenCalledOnce()
  })

  it("works without a reopen", () => {
    const stop = closeWhileCached(vi.fn())
    expect(() => pageshow(true)).not.toThrow()
    stop()
  })
})
