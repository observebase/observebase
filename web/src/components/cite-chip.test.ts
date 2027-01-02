import { describe, expect, it } from "vitest"

import { citeButtonClass, citeChipClass } from "./cite-chip"

describe("cite chip", () => {
  it("adds focus and press styling only for the button", () => {
    expect(citeChipClass).not.toContain("focus-visible")
    expect(citeButtonClass).toContain("focus-visible:ring-2")
    expect(citeButtonClass).toContain("aria-pressed:bg-primary")
  })
})
