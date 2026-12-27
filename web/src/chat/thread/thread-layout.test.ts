import { beforeEach, describe, expect, it, vi } from "vitest"

const key = "observebase-thread-layout"

async function freshLayout() {
  vi.resetModules()
  return (await import("./thread-layout")).useThreadLayout
}

beforeEach(() => localStorage.clear())

describe("thread layout", () => {
  it("opens threads in a split pane until the person chooses", async () => {
    expect((await freshLayout()).getState().layout).toBe("split")
  })

  it("remembers the choice on this device", async () => {
    ;(await freshLayout()).getState().setLayout("same")
    expect((await freshLayout()).getState().layout).toBe("same")
    ;(await freshLayout()).getState().setLayout("split")
    expect((await freshLayout()).getState().layout).toBe("split")
  })

  it("ignores a saved value it does not know", async () => {
    localStorage.setItem(key, "sideways")
    expect((await freshLayout()).getState().layout).toBe("split")
  })
})
