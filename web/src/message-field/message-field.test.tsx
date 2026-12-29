import { useRef, useState } from "react"
import { act, fireEvent, render, screen, waitFor } from "@testing-library/react"
import { beforeAll, beforeEach, describe, expect, it, vi } from "vitest"

import type { Mark } from "@/conversation/tokens"

import { MessageField } from "./message-field"
import type { FieldKeyEvent, TextField } from "./text-field"

vi.unmock("@/message-field/load-rich-field")

let field: TextField | null = null
const keys = vi.fn<(event: FieldKeyEvent) => void>()

function Host({
  initial = "",
  marks = [],
}: {
  initial?: string
  marks?: Mark[]
}) {
  const ref = useRef<TextField | null>(null)
  const [value, setValue] = useState(initial)
  return (
    <form>
      <MessageField
        field={ref}
        label="Message"
        placeholder="Ask"
        value={value}
        marks={marks}
        onChange={setValue}
        onKeyDown={(event) => {
          field = ref.current
          keys(event)
        }}
        textClassName=""
        heightClassName=""
      />
      <button type="button" onClick={() => setValue("Use **rate** on @Ada")}>
        Fill
      </button>
      <output>{value}</output>
    </form>
  )
}

async function rich() {
  await waitFor(() =>
    expect(screen.getByRole("textbox").tagName).not.toBe("TEXTAREA")
  )
  return screen.getByRole("textbox", { name: "Message" })
}

beforeAll(() => import("./rich-field"))

beforeEach(() => {
  field = null
  keys.mockReset()
})

describe("MessageField", () => {
  it("keeps the text, the caret and the focus when formatting loads", async () => {
    render(<Host initial="hello **you**" />)
    const plain = screen.getByRole("textbox")
    if (plain instanceof HTMLTextAreaElement) {
      act(() => {
        plain.focus()
        plain.setSelectionRange(3, 3)
      })
    }
    const element = await rich()
    expect(element).toHaveFocus()
    fireEvent.keyDown(element, { key: "x" })
    expect(field).toMatchObject({
      value: "hello **you**",
      selectionStart: 3,
      selectionEnd: 3,
      disabled: false,
      form: element.closest("form"),
    })
  }, 20_000)

  it("shows formatted words without their marks, and mentions as chips", async () => {
    render(<Host marks={[{ start: 16, end: 20, kind: "mention" }]} />)
    const element = await rich()
    expect(element).toHaveTextContent("Ask")
    fireEvent.click(screen.getByRole("button", { name: "Fill" }))
    expect(element).toHaveTextContent("Use rate on @Ada")
    expect(screen.getByText("rate")).toHaveClass("font-semibold")
    expect(screen.getByRole("status")).toHaveTextContent("Use **rate** on @Ada")
  })

  it("puts the caret after text its owner fills in", async () => {
    render(<Host initial="one" />)
    const element = await rich()
    fireEvent.click(screen.getByRole("button", { name: "Fill" }))
    fireEvent.keyDown(element, { key: "x" })
    expect(field).toMatchObject({ selectionStart: 20, selectionEnd: 20 })
  })

  it("keeps the lines of a text with Windows line endings", async () => {
    render(<Host initial={"one\r\ntwo\r\nthree"} />)
    await rich()
    expect(screen.getByRole("status").textContent).toBe("one\r\ntwo\r\nthree")
    expect(
      screen.getByRole("textbox").querySelectorAll(".cm-line")
    ).toHaveLength(3)
  })

  it("can be focused by the page", async () => {
    render(<Host initial="one" />)
    const element = await rich()
    expect(element).not.toHaveFocus()
    act(() => element.focus())
    expect(element).toHaveFocus()
  })

  it("lets its owner take a key before the editor does", async () => {
    keys.mockImplementation((event) => event.preventDefault())
    render(<Host initial="one" />)
    const element = await rich()
    fireEvent.keyDown(element, { key: "Enter" })
    expect(screen.getByRole("status")).toHaveTextContent(/^one$/)
    keys.mockImplementation(() => undefined)
    fireEvent.keyDown(element, { key: "b", ctrlKey: true })
    expect(screen.getByRole("status")).toHaveTextContent("****one")
  })
})
