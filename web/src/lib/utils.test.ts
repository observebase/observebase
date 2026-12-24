import { describe, expect, it } from "vitest"

import { cn } from "./utils"

describe("cn", () => {
  it("keeps a custom radius next to the stock ones", () => {
    expect(cn("rounded-item", "rounded-card")).toBe("rounded-card")
    expect(cn("rounded-card", "rounded-item")).toBe("rounded-item")
    expect(cn("rounded-item", "text-sm")).toBe("rounded-item text-sm")
    expect(cn("rounded-chip", "rounded-tile")).toBe("rounded-tile")
    expect(cn("rounded-control", "rounded-segment")).toBe("rounded-segment")
    expect(cn("rounded-segment", "rounded-control")).toBe("rounded-control")
  })
})
