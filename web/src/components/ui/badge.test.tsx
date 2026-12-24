import { render, screen } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { Badge } from "./badge"

describe("Badge", () => {
  it("centres its text on a 24px box with no vertical padding", () => {
    render(<Badge>Ask</Badge>)
    const chip = screen.getByText("Ask")
    expect(chip.className).toContain("inline-flex")
    expect(chip.className).toContain("items-center")
    expect(chip.className).toContain("h-6")
    expect(chip.className).toContain("leading-4")
    expect(chip.className).toContain("whitespace-nowrap")
    expect(chip.className).not.toMatch(/\bpy-/)
  })

  it("is muted unless told otherwise", () => {
    const { rerender } = render(<Badge>Ask</Badge>)
    expect(screen.getByText("Ask").className).toContain("bg-muted")
    rerender(<Badge variant="ok">Ask</Badge>)
    expect(screen.getByText("Ask").className).toContain(
      "bg-status-ok-container"
    )
  })

  it("lets a caller grow it past 24px and keeps its own height", () => {
    render(<Badge className="h-auto min-h-6">Set by FOO</Badge>)
    const chip = screen.getByText("Set by FOO")
    expect(chip.className).toContain("h-auto")
    expect(chip.className).not.toMatch(/(^| )h-6( |$)/)
  })

  it("keeps the 16px line when a caller sets a smaller font size", () => {
    render(
      <Badge className="h-5 text-11 leading-4 font-semibold">Failed</Badge>
    )
    const chip = screen.getByText("Failed")
    expect(chip.className).toContain("text-11")
    expect(chip.className).toContain("leading-4")
  })
})
