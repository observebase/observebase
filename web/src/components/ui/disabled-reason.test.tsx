import { render, screen } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { useDisabledReason } from "./disabled-reason"

function Control({ reason }: { reason: string | null }) {
  const { props, hint } = useDisabledReason(reason)
  return (
    <div>
      <button type="button" disabled={reason !== null} {...props}>
        Save
      </button>
      {hint}
    </div>
  )
}

describe("useDisabledReason", () => {
  it("describes a disabled control by its reason", () => {
    render(<Control reason="Tick at least one folder." />)
    const button = screen.getByRole("button", { name: "Save" })
    expect(button).toHaveAccessibleDescription("Tick at least one folder.")
    expect(button).toHaveAttribute("title", "Tick at least one folder.")
  })

  it("adds nothing without a reason", () => {
    render(<Control reason={null} />)
    const button = screen.getByRole("button", { name: "Save" })
    expect(button).not.toHaveAttribute("aria-describedby")
    expect(button).not.toHaveAttribute("title")
  })
})
