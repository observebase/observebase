import { describe, expect, it } from "vitest"

import { dockOf, heldPaneOf, isSidePanelCard, type DockState } from "./dock"
import { validateDashboardSearch } from "./search"

const closed: DockState = {
  open: false,
  layoutEditing: false,
  inspectable: false,
  specOpen: false,
}

describe("dock", () => {
  it.each([
    [{ tab: "discussion" }, closed, "discussion"],
    [{ tab: "discussion" }, { ...closed, open: true }, "discussion"],
    [{ tab: "chat" }, { ...closed, open: true }, "chat"],
    [{ tab: "activity" }, closed, "activity"],
    [{ thread: "t1" }, closed, "discussion"],
    [{ tab: "activity", thread: "t1" }, closed, "activity"],
    [{}, { ...closed, open: true }, "activity"],
    [{}, closed, null],
    [{ tab: "discussion", share: "1" }, closed, "share"],
    [{ tab: "discussion" }, { ...closed, layoutEditing: true }, null],
  ] as const)("opens %j with %j as %s", (raw, state, view) => {
    expect(dockOf(validateDashboardSearch({ ...raw }), state)).toBe(view)
  })

  it("holds the discussion pane while the layout is edited", () => {
    const search = validateDashboardSearch({ tab: "discussion" })
    expect(heldPaneOf(search, { ...closed, layoutEditing: true })).toBe(
      "discussion"
    )
  })

  it("counts the discussion among the side panel cards", () => {
    expect(isSidePanelCard("discussion")).toBe(true)
    expect(isSidePanelCard("inspect")).toBe(false)
  })
})
