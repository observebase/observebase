import { render, screen } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { describe, expect, it } from "vitest"

import { BylineName } from "./byline-name"

const pill = () =>
  screen.queryByText("Asked by Priya", {
    selector: "[role=dialog], [role=dialog] *",
  })

describe("BylineName", () => {
  it("names who an agent acted for in one tab stop that opens its pill on focus", async () => {
    const user = userEvent.setup()
    render(
      <>
        <BylineName name="Observer" acting="Asked by Priya" />
        <button type="button">Next</button>
      </>
    )
    const trigger = screen.getByRole("button", {
      name: /^Observer\s*,\s*Asked by Priya$/,
    })
    expect(pill()).toBeNull()
    await user.tab()
    expect(trigger).toHaveFocus()
    expect(
      await screen.findByText("Asked by Priya", {
        selector: "[role=dialog], [role=dialog] *",
      })
    ).toBeVisible()
    expect(trigger).toHaveFocus()
    await user.tab()
    expect(screen.getByRole("button", { name: "Next" })).toHaveFocus()
  })

  it("opens its pill on a tap and keeps it open on a second tap", async () => {
    const user = userEvent.setup()
    render(<BylineName name="Observer" acting="Asked by Priya" />)
    const trigger = screen.getByRole("button", {
      name: /^Observer\s*,\s*Asked by Priya$/,
    })
    await user.click(trigger)
    expect(
      await screen.findByText("Asked by Priya", {
        selector: "[role=dialog], [role=dialog] *",
      })
    ).toBeVisible()
    await user.click(trigger)
    expect(pill()).toBeVisible()
    await user.keyboard("{Escape}")
    expect(pill()).toBeNull()
  })

  it("names the client in the pill of a user who went through it", async () => {
    const user = userEvent.setup()
    render(<BylineName name="Priya" acting="Via Cursor" />)
    await user.tab()
    expect(
      await screen.findByText("Via Cursor", {
        selector: "[role=dialog], [role=dialog] *",
      })
    ).toBeVisible()
  })

  it("is plain text when a user acted themselves", async () => {
    const user = userEvent.setup()
    render(<BylineName name="Priya" acting={null} />)
    expect(screen.queryByRole("button")).toBeNull()
    await user.tab()
    expect(document.body).toHaveFocus()
  })
})
