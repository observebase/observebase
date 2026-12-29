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
    ).toMatchObject({ at, foldsSidebar: folds, canSwitch: at === "beside" })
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
    ).toEqual({
      at: "phone",
      foldsSidebar: false,
      canSwitch: false,
      trace: { beside: false, foldsSidebar: false, insteadOfThread: false },
    })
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
      ).toMatchObject({ at: "instead", foldsSidebar: false, canSwitch })
    }
  )

  it.each([
    ["a third panel fits", 1528, [], "split", false, false],
    ["it fits only without the sidebar", 1527, [], "split", true, false],
    ["it fits only in the place of the thread", 1331, [], "split", false, true],
    ["the discussion is open too", 1888, [360], "split", false, false],
    ["the thread has the page to itself", 1168, [], "same", false, false],
  ] as const)(
    "finds a place for the trace when %s",
    (_when, viewport, otherPanels, layout, foldsSidebar, insteadOfThread) => {
      expect(
        threadPlacement({
          phone: false,
          viewport,
          sidebar: open,
          otherPanels,
          layout,
        }).trace
      ).toEqual({ beside: true, foldsSidebar, insteadOfThread })
    }
  )

  it("keeps a thread in its place when it has a panel or page of its own", () => {
    expect(
      threadPlacement({
        phone: false,
        viewport: 2300,
        sidebar: folded,
        otherPanels: [360],
        layout: "split",
        inPlace: true,
      })
    ).toMatchObject({
      at: "instead",
      canSwitch: false,
      trace: { beside: true },
    })
  })
})
