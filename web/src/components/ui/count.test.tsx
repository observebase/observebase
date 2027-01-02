import { render, screen } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { Count } from "./count"

function counted() {
  return screen.getByText(/\d/)
}

describe("Count", () => {
  it("caps at the given number, groups thousands and marks more", () => {
    const { rerender } = render(<Count value={99} cap={99} />)
    expect(counted()).toHaveTextContent("99")
    rerender(<Count value={100} cap={99} />)
    expect(counted()).toHaveTextContent("99+")
    rerender(<Count value={71996} />)
    expect(counted()).toHaveTextContent("71,996")
    rerender(<Count value={500} more />)
    expect(counted()).toHaveTextContent("500+")
  })

  it("shows zero for a neutral count and hides it for unread", () => {
    const { container, rerender } = render(<Count value={0} />)
    expect(container).toHaveTextContent("0")
    rerender(<Count value={0} tone="unread" />)
    expect(container).toBeEmptyDOMElement()
  })
})
