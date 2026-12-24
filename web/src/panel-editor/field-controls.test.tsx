import { render, screen } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { describe, expect, it, vi } from "vitest"

import { SelectField } from "./field-controls"

const options = [
  { value: "", label: "Default (Absolute)" },
  { value: "percentage", label: "Percentage" },
]

describe("SelectField", () => {
  it("names the default when nothing is stored, and clears back to it", async () => {
    const user = userEvent.setup()
    const onChange = vi.fn()
    const { rerender } = render(
      <SelectField
        label="Threshold mode"
        value=""
        options={options}
        disabled={false}
        onChange={onChange}
      />
    )
    expect(
      screen.getByRole("combobox", { name: "Threshold mode" })
    ).toHaveTextContent("Default (Absolute)")
    rerender(
      <SelectField
        label="Threshold mode"
        value="percentage"
        options={options}
        disabled={false}
        onChange={onChange}
      />
    )
    await user.click(screen.getByRole("combobox", { name: "Threshold mode" }))
    await user.click(
      await screen.findByRole("option", { name: "Default (Absolute)" })
    )
    expect(onChange).toHaveBeenLastCalledWith("")
  })
})
