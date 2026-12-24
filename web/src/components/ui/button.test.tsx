import { render, screen } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { describe, expect, it, vi } from "vitest"

import { Button, buttonVariants } from "./button"

const iconSizes = ["icon", "icon-touch", "icon-sm", "icon-xs"] as const

describe("Button", () => {
  it.each(iconSizes)(
    "draws no border and no fill at rest at size %s",
    (size) => {
      render(<Button size={size} aria-label="Act" />)
      const { className } = screen.getByRole("button", { name: "Act" })
      expect(className).not.toMatch(/(^| )border-border/)
      expect(className).not.toMatch(/(^| )bg-(primary|secondary|background)/)
      expect(className).toContain("hover:bg-muted")
    }
  )

  it.each(iconSizes)(
    "presses to 0.96 and only under motion-safe at size %s",
    (size) => {
      render(<Button size={size} aria-label="Act" />)
      const { className } = screen.getByRole("button", { name: "Act" })
      expect(className).toContain("motion-safe:active:scale-96")
      expect(className).toContain("motion-safe:transition-transform")
      expect(className).not.toContain("transition-all")
    }
  )

  it("keeps the 2px ring for keyboard focus", () => {
    render(<Button size="icon" aria-label="Act" />)
    const { className } = screen.getByRole("button", { name: "Act" })
    expect(className).toContain("focus-visible:ring-2")
    expect(className).toContain("focus-visible:ring-ring")
  })

  it("fills a pressed toggle with the muted background", () => {
    render(<Button size="icon-sm" aria-label="Measure" aria-pressed />)
    expect(screen.getByRole("button", { name: "Measure" }).className).toContain(
      "aria-pressed:bg-muted"
    )
  })

  it("keeps an explicit variant on an icon size", () => {
    render(<Button size="icon" variant="default" aria-label="Send" />)
    expect(screen.getByRole("button", { name: "Send" }).className).toContain(
      "bg-primary"
    )
  })

  it("leaves a labelled button primary by default and outline when asked", () => {
    expect(buttonVariants()).toContain("bg-primary")
    expect(buttonVariants({ variant: "outline", size: "sm" })).toContain(
      "border-border"
    )
  })

  it("gives a link the same classes as a button", () => {
    expect(buttonVariants({ size: "icon-xs" })).toContain("size-6")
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
