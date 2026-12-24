import { describe, expect, it } from "vitest"

import {
  fittedValueSize,
  sparklineHeightFor,
  valueBaseSize,
  valueCeiling,
} from "./stat-grid"

describe("stat tile growth", () => {
  it("keeps the base size and the strip in a tile of ordinary height", () => {
    expect(valueCeiling(120)).toBe(valueBaseSize)
    expect(valueCeiling(160)).toBe(valueBaseSize)
    expect(sparklineHeightFor(120)).toBe(32)
  })

  it("grows the value and the sparkline with the tile height", () => {
    expect(valueCeiling(360)).toBeGreaterThan(valueBaseSize)
    expect(valueCeiling(740)).toBe(144)
    expect(sparklineHeightFor(740)).toBeGreaterThan(150)
  })

  it("stops growing the value at 144px in a very tall tile", () => {
    expect(valueCeiling(2000)).toBe(144)
    expect(fittedValueSize("0.35", 5000, 2000)).toBe(144)
  })

  it("still shrinks a long value to the room it has", () => {
    expect(fittedValueSize("1,234,567.89", 120, 740)).toBe(16)
    expect(fittedValueSize("0.35", 1300, 740)).toBe(144)
    expect(fittedValueSize("0.35", 300, 100)).toBe(valueBaseSize)
  })
})
