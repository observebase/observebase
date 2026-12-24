import { vi } from "vitest"

export function screenWidth(width: number) {
  const real = window.matchMedia.bind(window)
  vi.spyOn(window, "matchMedia").mockImplementation((query) => {
    const max = /max-width:\s*(\d+)px/.exec(query)
    return Object.defineProperty(real(query), "matches", {
      value: max === null ? false : width <= Number(max[1]),
    })
  })
}
