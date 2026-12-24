import { render, screen } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { must } from "@/test/must"

import { UnitInput } from "./unit-input"

describe("UnitInput", () => {
  it("keeps the unit in one nowrap addon inside the input group", () => {
    render(<UnitInput aria-label="Run time limit" suffix="minutes" />)
    const unit = screen.getByText("minutes")
    expect(unit).toHaveClass("whitespace-nowrap")
    const input = screen.getByLabelText("Run time limit")
    const group = must(
      input.closest<HTMLElement>('[data-slot="input-group"]') ?? undefined
    )
    expect(group).toContainElement(unit)
    expect(unit.closest('[data-slot="input-group-addon"]')).toHaveAttribute(
      "data-align",
      "inline-end"
    )
  })

  it("puts a prefix before the input", () => {
    render(<UnitInput aria-label="Spend" prefix="$" />)
    expect(
      screen.getByText("$").closest('[data-slot="input-group-addon"]')
    ).toHaveAttribute("data-align", "inline-start")
  })

  it("passes aria-invalid to the input so the group shows the error ring", () => {
    render(<UnitInput aria-label="Days" suffix="days" aria-invalid />)
    expect(screen.getByLabelText("Days")).toHaveAttribute(
      "aria-invalid",
      "true"
    )
  })
})
