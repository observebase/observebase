import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

describe("home dashboard check in a workspace", () => {
  let home: typeof import("./home-dashboard")

  beforeEach(async () => {
    sessionStorage.clear()
    history.replaceState(null, "", "/w/payments/")
    vi.resetModules()
    home = await import("./home-dashboard")
  })

  afterEach(() => {
    sessionStorage.clear()
    history.replaceState(null, "", "/")
  })

  it("remembers the check for this workspace only", () => {
    home.markHomeChecked()
    expect(
      sessionStorage.getItem("observebase.home-dashboard-checked:payments")
    ).toBe("1")
    expect(
      sessionStorage.getItem("observebase.home-dashboard-checked")
    ).toBeNull()

    home.forgetHomeChecked()
    expect(
      sessionStorage.getItem("observebase.home-dashboard-checked:payments")
    ).toBeNull()
  })
})
