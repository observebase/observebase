import { render, screen } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { describe, expect, it } from "vitest"

import { Checkbox } from "./checkbox"

describe("Checkbox", () => {
  it("toggles from the keyboard", async () => {
    const user = userEvent.setup()
    render(<Checkbox aria-label="Notify" />)
    const box = screen.getByRole("checkbox", { name: "Notify" })
    await user.tab()
    expect(box).toHaveFocus()
    await user.keyboard(" ")
    expect(box).toBeChecked()
  })

  it("shows a dash instead of a tick while some of its group is chosen", () => {
    render(<Checkbox aria-label="All" indeterminate />)
    const box = screen.getByRole("checkbox", { name: "All" })
    expect(box).toHaveAttribute("aria-checked", "mixed")
    expect(box).toHaveClass("data-indeterminate:bg-primary")
    expect(box.querySelector("svg.lucide-minus")).not.toBeNull()
    expect(box.querySelector("svg.lucide-check")).toBeNull()
  })

  it("shows a tick when checked", () => {
    render(<Checkbox aria-label="One" defaultChecked />)
    const box = screen.getByRole("checkbox", { name: "One" })
    expect(box.querySelector("svg.lucide-check")).not.toBeNull()
  })
})
