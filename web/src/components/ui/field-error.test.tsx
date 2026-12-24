import { render, screen, waitFor } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { useDisabledReason } from "./disabled-reason"
import { FieldError, focusFirstInvalid, invalidProps } from "./field-error"
import { Input } from "./input"

describe("field errors", () => {
  function Form({ message }: { message: string | null }) {
    return (
      <form>
        <Input aria-label="First" />
        <Input aria-label="Second" {...invalidProps("second-error", message)} />
        <Input aria-label="Third" {...invalidProps("third-error", message)} />
        {message === null ? null : (
          <FieldError id="second-error">{message}</FieldError>
        )}
      </form>
    )
  }

  it("links the message to the field and marks it invalid", () => {
    render(<Form message="Too long" />)
    const field = screen.getByLabelText("Second")
    expect(field).toHaveAttribute("aria-invalid", "true")
    expect(field).toHaveAttribute("aria-describedby", "second-error")
    expect(screen.getByRole("alert")).toHaveTextContent("Too long")
    expect(screen.getByRole("alert")).toHaveAttribute("id", "second-error")
  })

  it("clears the marks as soon as the message is gone", () => {
    const { rerender } = render(<Form message="Too long" />)
    rerender(<Form message={null} />)
    const field = screen.getByLabelText("Second")
    expect(field).not.toHaveAttribute("aria-invalid")
    expect(field).not.toHaveAttribute("aria-describedby")
    expect(screen.queryByRole("alert")).toBeNull()
  })

  it("moves focus to the first invalid field", async () => {
    const { container } = render(<Form message="Too long" />)
    focusFirstInvalid(container)
    await waitFor(() => expect(screen.getByLabelText("Second")).toHaveFocus())
  })

  it("keeps the error colour on the focus ring of an invalid field", () => {
    render(<Form message="Too long" />)
    const { className } = screen.getByLabelText("Second")
    expect(className).toContain("aria-invalid:focus-visible:ring-destructive")
    expect(className).not.toContain("aria-invalid:focus-visible:ring-ring")
  })
})

describe("useDisabledReason", () => {
  function Action({ reason }: { reason: string | null }) {
    const disabled = useDisabledReason(reason)
    return (
      <div>
        <button disabled={reason !== null} {...disabled.props}>
          Import
        </button>
        {disabled.hint}
      </div>
    )
  }

  it("describes a disabled action by its visible reason", () => {
    render(<Action reason="Tick at least one folder." />)
    const button = screen.getByRole("button", { name: "Import" })
    expect(button).toHaveAccessibleDescription("Tick at least one folder.")
    expect(button).toHaveAttribute("title", "Tick at least one folder.")
    expect(screen.getByText("Tick at least one folder.")).toBeVisible()
  })

  it("adds nothing when the action is enabled", () => {
    render(<Action reason={null} />)
    const button = screen.getByRole("button", { name: "Import" })
    expect(button).not.toHaveAttribute("aria-describedby")
    expect(button).not.toHaveAttribute("title")
  })
})
