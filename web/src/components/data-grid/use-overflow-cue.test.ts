import { describe, expect, it } from "vitest"

import { scrollsSideways } from "./use-overflow-cue"

function viewport(scrollWidth: number, clientWidth: number) {
  const element = document.createElement("div")
  Object.defineProperty(element, "scrollWidth", { value: scrollWidth })
  Object.defineProperty(element, "clientWidth", { value: clientWidth })
  return element
}

describe("scrollsSideways", () => {
  it("is true when the columns are wider than the viewport", () => {
    expect(scrollsSideways(viewport(1010, 758))).toBe(true)
  })

  it("is false when everything fits", () => {
    expect(scrollsSideways(viewport(758, 758))).toBe(false)
    expect(scrollsSideways(viewport(759, 758))).toBe(false)
  })

  it("is false without a viewport", () => {
    expect(scrollsSideways(null)).toBe(false)
  })
})
