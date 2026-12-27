import { describe, expect, it } from "vitest"

import { threadPlacement } from "./thread-placement"

const open = 248
const folded = 52

describe("threadPlacement", () => {
  it.each([
    ["the page and thread fit", 1168, open, [], "beside", false],
    ["they fit only without the sidebar", 1167, open, [], "beside", true],
    ["they do not fit", 971, open, [], "instead", false],
    ["another panel is open too", 1528, open, [360], "beside", false],
    [
      "another panel needs the sidebar's room",
      1400,
      open,
      [360],
      "beside",
      true,
    ],
    ["another panel leaves no room", 1331, folded, [360], "instead", false],
    ["an editor is open", 1532, folded, [560], "beside", false],
  ] as const)("when %s", (_when, viewport, sidebar, otherPanels, at, folds) => {
    expect(
      threadPlacement({
        phone: false,
        viewport,
        sidebar,
        otherPanels,
        layout: "split",
      })
    ).toEqual({ at, foldsSidebar: folds, canSwitch: at === "beside" })
  })

  it("fills the screen on a phone", () => {
    expect(
      threadPlacement({
        phone: true,
        viewport: 390,
        sidebar: open,
        otherPanels: [],
        layout: "split",
      })
    ).toEqual({ at: "phone", foldsSidebar: false, canSwitch: false })
  })

  it.each([
    ["both would fit", 1168, true],
    ["both would fit without the sidebar", 1167, true],
    ["a split would not fit", 971, false],
  ] as const)(
    "keeps the thread in the same pane when the person chose it and %s",
    (_when, viewport, canSwitch) => {
      expect(
        threadPlacement({
          phone: false,
          viewport,
          sidebar: open,
          otherPanels: [],
          layout: "same",
        })
      ).toEqual({ at: "instead", foldsSidebar: false, canSwitch })
    }
  )
})
