import { render, screen } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { afterEach, expect, it, vi } from "vitest"

import { EditorBoundary } from "./editor-boundary"

afterEach(() => vi.restoreAllMocks())

it("says that the editor starts over when it is retried after a crash", async () => {
  vi.spyOn(console, "error").mockImplementation(() => undefined)
  let crashes = true
  const onRetry = vi.fn()
  function Editor() {
    if (crashes) throw new Error("broken")
    return <p>Editor</p>
  }
  render(
    <EditorBoundary onRetry={onRetry}>
      <Editor />
    </EditorBoundary>
  )
  expect(onRetry).not.toHaveBeenCalled()
  crashes = false
  await userEvent.click(screen.getByRole("button", { name: "Retry" }))
  expect(onRetry).toHaveBeenCalledOnce()
  expect(screen.getByText("Editor")).toBeInTheDocument()
})
