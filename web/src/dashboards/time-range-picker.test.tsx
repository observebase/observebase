import { render, screen } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { describe, expect, it, vi } from "vitest"

import { TimeRangeControl } from "./time-range-picker"

function open(value = { from: "now-1h", to: "now" }) {
  const onChange = vi.fn()
  render(
    <TimeRangeControl
      value={value}
      onChange={onChange}
      zone="Asia/Kolkata"
      defaultOpen
    />
  )
  return { user: userEvent.setup(), onChange }
}

describe("the time range picker", () => {
  it("shows an absolute range on the clock of its zone, not as ISO", () => {
    open({
      from: "2026-12-08T14:00:29.000Z",
      to: "2026-12-08T16:00:29.000Z",
    })
    expect(screen.getByLabelText("From")).toHaveValue("2026-12-08 19:30:29")
    expect(screen.getByLabelText("To")).toHaveValue("2026-12-08 21:30:29")
  })

  it("clears the error as soon as the range is valid again", async () => {
    const { user, onChange } = open()
    const from = screen.getByLabelText("From")
    await user.clear(from)
    await user.type(from, "garbage")
    await user.click(screen.getByRole("button", { name: "Apply" }))
    expect(await screen.findByRole("alert")).toBeInTheDocument()
    expect(from).toHaveAttribute("aria-invalid", "true")

    await user.clear(from)
    await user.type(from, "now-3h")
    expect(screen.queryByRole("alert")).toBeNull()
    expect(from).not.toHaveAttribute("aria-invalid")
    expect(onChange).not.toHaveBeenCalled()
  })

  it("keeps a typed range on the same instant when the zone changes while open", () => {
    const value = {
      from: "2026-12-08T14:00:29.000Z",
      to: "2026-12-08T16:00:29.000Z",
    }
    const { rerender } = render(
      <TimeRangeControl
        value={value}
        onChange={vi.fn()}
        zone="Asia/Kolkata"
        defaultOpen
      />
    )
    rerender(
      <TimeRangeControl
        value={value}
        onChange={vi.fn()}
        zone="UTC"
        defaultOpen
      />
    )
    expect(screen.getByLabelText("From")).toHaveValue("2026-12-08 14:00:29")
    expect(screen.getByLabelText("To")).toHaveValue("2026-12-08 16:00:29")
  })
})
