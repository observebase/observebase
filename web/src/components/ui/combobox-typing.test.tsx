import { render, screen } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { describe, expect, it } from "vitest"

import {
  Combobox,
  ComboboxContent,
  ComboboxInput,
  ComboboxItem,
  ComboboxList,
} from "./combobox"

describe("Combobox typing", () => {
  const units = ["None", "Seconds", "Milliseconds"]

  it("replaces the shown label when the user types", async () => {
    const user = userEvent.setup()
    render(
      <Combobox items={units} defaultValue="None">
        <ComboboxInput aria-label="Unit" />
        <ComboboxContent>
          <ComboboxList>
            {(item: string) => (
              <ComboboxItem key={item} value={item}>
                {item}
              </ComboboxItem>
            )}
          </ComboboxList>
        </ComboboxContent>
      </Combobox>
    )
    const input = screen.getByRole("combobox", { name: "Unit" })
    expect(input).toHaveValue("None")
    await user.click(input)
    await user.keyboard("ms")
    expect(input).toHaveValue("ms")
  })

  it("selects the label when the field is reached by keyboard", async () => {
    const user = userEvent.setup()
    render(
      <Combobox items={units} defaultValue="Seconds">
        <ComboboxInput aria-label="Unit" />
        <ComboboxContent>
          <ComboboxList>
            {(item: string) => (
              <ComboboxItem key={item} value={item}>
                {item}
              </ComboboxItem>
            )}
          </ComboboxList>
        </ComboboxContent>
      </Combobox>
    )
    const input = screen.getByRole("combobox", { name: "Unit" })
    await user.tab()
    expect(input).toHaveFocus()
    await user.keyboard("m")
    expect(input).toHaveValue("m")
  })
})
