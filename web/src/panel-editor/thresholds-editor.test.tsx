import { useReducer } from "react"
import { render, screen } from "@testing-library/react"
import userEvent from "@testing-library/user-event"
import { expect, it } from "vitest"

import type { DataPanel } from "@/spec"

import { draftReducer, startDraft } from "./draft"
import { ThresholdsEditor } from "./thresholds-editor"

const chart: DataPanel = {
  id: "s1",
  type: "timeseries",
  title: "Errors",
  gridPos: { x: 0, y: 0, w: 12, h: 4 },
  datasource: "ch",
  queries: [{ query: "SELECT 1" }],
  thresholds: [
    { color: "ok" },
    { value: 5, color: "warning" },
    { value: 9, color: "critical" },
  ],
}

it("takes a custom color once it is whole, and drops a removed row", async () => {
  const shown: { thresholds: unknown } = { thresholds: undefined }
  function Editor() {
    const [{ panel }, dispatch] = useReducer(draftReducer, startDraft(1, chart))
    const thresholds = "thresholds" in panel ? panel.thresholds : undefined
    shown.thresholds = thresholds
    return (
      <ThresholdsEditor
        thresholds={thresholds}
        dispatch={dispatch}
        readOnly={false}
      />
    )
  }
  render(<Editor />)
  const user = userEvent.setup()
  await user.click(
    screen.getByRole("combobox", { name: "Color of threshold 2" })
  )
  await user.click(await screen.findByRole("option", { name: "Custom color" }))
  const hex = screen.getByRole("textbox", { name: "Hex color of threshold 2" })
  await user.clear(hex)
  await user.type(hex, "#12")
  expect(hex).toHaveAccessibleDescription("Use a color like #2a78d6.")
  await user.type(hex, "3456")
  expect(hex).not.toHaveAccessibleDescription()
  await user.click(
    screen.getByRole("button", { name: "Remove Critical threshold" })
  )
  expect(shown.thresholds).toEqual([
    { color: "ok" },
    { value: 5, color: "#123456" },
  ])
})
