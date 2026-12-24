import { useState } from "react"
import { fireEvent, render, screen } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { describe, expect, it } from "vitest"

import { must } from "@/test/must"

import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "./select"

describe("Select", () => {
  const long = "Payment charges per minute by outcome"

  function Choice({ placeholder }: { placeholder?: string }) {
    const [value, setValue] = useState<string | null>(null)
    return (
      <Select
        items={[{ value: "a", label: long }]}
        value={value}
        onValueChange={setValue}
      >
        <SelectTrigger aria-label="Panel">
          {placeholder === undefined ? (
            <SelectValue />
          ) : (
            <SelectValue placeholder={placeholder} />
          )}
        </SelectTrigger>
        <SelectContent>
          <SelectItem value="a">{long}</SelectItem>
        </SelectContent>
      </Select>
    )
  }

  it("shows a placeholder instead of an empty box", () => {
    render(<Choice />)
    expect(screen.getByRole("combobox", { name: "Panel" })).toHaveTextContent(
      "Select an option"
    )
  })

  it("shows the placeholder the caller gives", () => {
    render(<Choice placeholder="Choose a panel" />)
    expect(screen.getByRole("combobox", { name: "Panel" })).toHaveTextContent(
      "Choose a panel"
    )
  })

  it("truncates the chosen label in the trigger", async () => {
    const user = userEvent.setup()
    render(<Choice />)
    await user.click(screen.getByRole("combobox", { name: "Panel" }))
    await user.click(await screen.findByRole("option", { name: long }))
    const trigger = screen.getByRole("combobox", { name: "Panel" })
    const value = trigger.querySelector('[data-slot="select-value"]')
    expect(value).toHaveClass("truncate", "min-w-0")
    expect(value).toHaveTextContent(long)
  })

  it("titles an option that is cut and not one that fits", async () => {
    const user = userEvent.setup()
    render(<Choice />)
    await user.click(screen.getByRole("combobox", { name: "Panel" }))
    const option = await screen.findByRole("option", { name: long })
    const text = must(option.firstElementChild ?? undefined)
    Object.defineProperty(text, "scrollWidth", {
      value: 268,
      configurable: true,
    })
    Object.defineProperty(text, "clientWidth", { value: 262 })
    fireEvent.pointerEnter(text)
    expect(text).toHaveAttribute("title", long)
    Object.defineProperty(text, "scrollWidth", {
      value: 100,
      configurable: true,
    })
    fireEvent.pointerEnter(text)
    expect(text).not.toHaveAttribute("title")
  })
})
