import { describe, expect, it } from "vitest"

import { autoRefreshTag } from "./time-picker-settings"

describe("autoRefreshTag", () => {
  it("shows the interval only while auto-refresh is on", () => {
    expect(autoRefreshTag("30s")).toBe("30s")
    expect(autoRefreshTag("1m")).toBe("1m")
    expect(autoRefreshTag("off")).toBeNull()
  })

  it("shows nothing for a value that does not refresh", () => {
    expect(autoRefreshTag("soon")).toBeNull()
    expect(autoRefreshTag("0s")).toBeNull()
  })
})
