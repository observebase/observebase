import { render, screen } from "@testing-library/react"
import { describe, expect, it } from "vitest"

import { MarkdownCell } from "./markdown"

describe("MarkdownCell", () => {
  it("a cell value holding raw HTML renders it as text", () => {
    const view = render(
      <MarkdownCell
        value={'<div style="position:fixed">Pay here</div>'}
        grows
      />
    )
    expect(view.container.querySelector("[data-markdown-cell] div")).toBeNull()
    expect(
      screen.getByText('<div style="position:fixed">Pay here</div>', {
        exact: false,
      })
    ).toBeInTheDocument()
  })

  it("inline HTML in a sentence shows verbatim beside markdown", () => {
    const view = render(
      <MarkdownCell value="error: <nil> pointer in **req**" grows />
    )
    const cell = view.container.querySelector("[data-markdown-cell]")
    expect(cell).toHaveTextContent("error: <nil> pointer in req")
    expect(view.container.querySelector("nil")).toBeNull()
    expect(view.container.querySelector("strong")).toHaveTextContent("req")
  })

  it("a cell image renders as a link", () => {
    const view = render(
      <MarkdownCell value="![logo](https://example.com/logo.png)" grows />
    )
    expect(view.container.querySelector("img")).toBeNull()
    expect(screen.getByRole("link", { name: "logo" })).toHaveAttribute(
      "href",
      "https://example.com/logo.png"
    )
  })

  it("a cell still renders markdown", () => {
    const view = render(
      <MarkdownCell
        value={"**bold**\n\n- one\n- two\n\n[docs](https://example.com/docs)"}
        grows
      />
    )
    expect(view.container.querySelector("strong")).toHaveTextContent("bold")
    expect(view.container.querySelectorAll("li")).toHaveLength(2)
    expect(screen.getByRole("link", { name: "docs" })).toHaveAttribute(
      "href",
      "https://example.com/docs"
    )
  })
})
