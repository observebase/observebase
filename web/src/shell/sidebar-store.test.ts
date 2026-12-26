import { afterEach, describe, expect, it, vi } from "vitest"

afterEach(() => {
  localStorage.clear()
  vi.resetModules()
})

describe("the closed parts of the sidebar", () => {
  it.each([
    ['["/logs","manage"]', ["/logs", "manage"]],
    ["{", []],
    ['{"closed":true}', []],
    ["[1]", []],
  ])("reads %s as %j", async (stored, closed) => {
    localStorage.setItem("observebase-sidebar-closed", stored)
    const { useSidebarStore } = await import("./sidebar-store")
    expect(useSidebarStore.getState().closed).toEqual(closed)
  })
})
