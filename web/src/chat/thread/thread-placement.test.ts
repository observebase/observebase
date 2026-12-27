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
      threadPlacement({ phone: false, viewport, sidebar, otherPanels })
    ).toEqual({ at, foldsSidebar: folds })
  })

  it("fills the screen on a phone", () => {
    expect(
      threadPlacement({
        phone: true,
        viewport: 390,
        sidebar: open,
        otherPanels: [],
      })
    ).toEqual({ at: "phone", foldsSidebar: false })
  })
})
