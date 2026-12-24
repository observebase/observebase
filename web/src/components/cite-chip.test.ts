import { describe, expect, it } from "vitest"

import { citeButtonClass, citeChipClass } from "./cite-chip"

describe("cite chip", () => {
  it("centres its text on a 16px box", () => {
    for (const className of [citeChipClass, citeButtonClass]) {
      expect(className).toContain("inline-flex")
      expect(className).toContain("items-center")
      expect(className).toContain("justify-center")
      expect(className).toContain("h-4")
      expect(className).toContain("leading-4")
    }
  })

  it("adds focus and press styling only for the button", () => {
    expect(citeChipClass).not.toContain("focus-visible")
    expect(citeButtonClass).toContain("focus-visible:ring-2")
    expect(citeButtonClass).toContain("aria-pressed:bg-primary")
  })
})
