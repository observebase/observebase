import { render, screen } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { Alert, AlertDescription, AlertTitle } from "./alert"

describe("Alert", () => {
  it("is an alert named by its text", () => {
    render(
      <Alert variant="destructive">
        <AlertTitle>Could not load dashboards</AlertTitle>
        <AlertDescription>Check your connection.</AlertDescription>
      </Alert>
    )
    const alert = screen.getByRole("alert")
    expect(alert).toHaveTextContent("Could not load dashboards")
    expect(alert).toHaveTextContent("Check your connection.")
    expect(alert).toHaveClass("text-destructive")
  })

  it("keeps the role and tabIndex a caller sets", () => {
    render(
      <Alert role="status" tabIndex={-1}>
        <AlertDescription>Saved meanwhile.</AlertDescription>
      </Alert>
    )
    const note = screen.getByRole("status")
    expect(note).toHaveAttribute("tabindex", "-1")
    expect(note).not.toHaveClass("text-destructive")
  })
})
