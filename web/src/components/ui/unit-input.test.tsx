import { render, screen } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { UnitInput } from "./unit-input"

describe("UnitInput", () => {
  it("passes aria-invalid to the input so the group shows the error ring", () => {
    render(<UnitInput aria-label="Days" suffix="days" aria-invalid />)
    expect(screen.getByLabelText("Days")).toHaveAttribute(
      "aria-invalid",
      "true"
    )
  })
})
