import { describe, expect, it } from "vitest"

import { zoneTag } from "./view-zone"

describe("zoneTag", () => {
  it("adds nothing for the browser's zone", () => {
    expect(zoneTag("browser", "Asia/Kolkata")).toBeNull()
    expect(zoneTag("Asia/Kolkata", "Asia/Kolkata")).toBeNull()
    expect(zoneTag("utc", "UTC")).toBeNull()
  })

  it("names any other zone", () => {
    expect(zoneTag("utc", "Asia/Kolkata")).toBe("UTC")
    expect(zoneTag("Asia/Tokyo", "Asia/Kolkata")).toBe("Asia/Tokyo")
  })
})
