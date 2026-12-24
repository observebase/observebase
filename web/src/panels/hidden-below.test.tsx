import { useRef } from "react"
import { render, screen } from "@testing-library/react"
import { describe, expect, it, vi } from "vitest"

import { countBelow, MoreBelow, useHiddenBelow } from "./hidden-below"

function rect(top: number, bottom: number): DOMRect {
  return DOMRect.fromRect({ x: 0, y: top, width: 100, height: bottom - top })
}

function Region({ rows }: { rows: number }) {
  const ref = useRef<HTMLDivElement>(null)
  const below = useHiddenBelow(ref, rows)
  return (
    <div ref={ref} data-testid="region">
      {Array.from({ length: rows }, (_, index) => (
        <div key={index} data-row={index} />
      ))}
      <MoreBelow count={below} />
    </div>
  )
}

describe("rows hidden below a scroll region", () => {
  it("counts rows whose bottom edge is past the visible bottom", () => {
    expect(countBelow([20, 40, 60, 80], 50)).toBe(2)
    expect(countBelow([20, 40], 50)).toBe(0)
    expect(countBelow([50.4], 50)).toBe(0)
  })

  it("says how many rows the region cuts off", () => {
    vi.spyOn(HTMLElement.prototype, "clientHeight", "get").mockReturnValue(50)
    vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(
      function (this: HTMLElement) {
        const row = this.dataset.row
        return row === undefined
          ? rect(0, 50)
          : rect(Number(row) * 20, Number(row) * 20 + 20)
      }
    )
    const { rerender } = render(<Region rows={5} />)
    expect(screen.getByText("+3 more")).toBeInTheDocument()
    rerender(<Region rows={2} />)
    expect(screen.queryByText(/more/)).not.toBeInTheDocument()
    vi.restoreAllMocks()
  })
})
