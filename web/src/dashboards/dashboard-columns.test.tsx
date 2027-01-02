import { render, screen } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { TitleHeader } from "./list-selection"

describe("the title column gutter", () => {
  it("shows a plain Title header without a selection", () => {
    render(<TitleHeader />)
    expect(screen.getByText("Title")).toBeInTheDocument()
    expect(screen.queryByRole("checkbox")).not.toBeInTheDocument()
  })
})
