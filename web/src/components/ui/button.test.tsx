import { render, screen } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { describe, expect, it, vi } from "vitest"

import { Button } from "./button"

describe("Button", () => {
  it("keeps the 2px ring for keyboard focus", () => {
    render(<Button size="icon" aria-label="Act" />)
    const { className } = screen.getByRole("button", { name: "Act" })
    expect(className).toContain("focus-visible:ring-2")
    expect(className).toContain("focus-visible:ring-ring")
  })

  it("fires onClick and keeps the keyboard", async () => {
    const user = userEvent.setup()
    const onClick = vi.fn()
    render(<Button size="icon" aria-label="Act" onClick={onClick} />)
    await user.tab()
    expect(screen.getByRole("button", { name: "Act" })).toHaveFocus()
    await user.keyboard("{Enter}")
    expect(onClick).toHaveBeenCalledTimes(1)
  })
})
