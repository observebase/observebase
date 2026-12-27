import { describe, expect, it } from "vitest"

import { mostWidth, pageAndPanelsFit, sharedWidths } from "./panel-room"

const chat = { id: "chat", min: 360, wanted: 500 }
const thread = { id: "thread", min: 360, wanted: 450 }

describe("pageAndPanelsFit", () => {
  it.each([
    [920, [360], true],
    [919, [360], false],
    [1280, [360, 360], true],
    [1279, [360, 360], false],
  ])(
    "says whether %i px holds the page and panels of %j: %s",
    (room, panels, fits) => {
      expect(pageAndPanelsFit(room, panels)).toBe(fits)
    }
  )
})

describe("sharedWidths", () => {
  it("gives every panel the width it wants when there is room", () => {
    expect([...sharedWidths(1600, [thread, chat])]).toEqual([
      ["thread", 450],
      ["chat", 500],
    ])
  })

  it("gives the latest panel its width first and never goes under the least width", () => {
    expect([...sharedWidths(1400, [thread, chat])]).toEqual([
      ["thread", 450],
      ["chat", 390],
    ])
    expect([...sharedWidths(1280, [thread, chat])]).toEqual([
      ["thread", 360],
      ["chat", 360],
    ])
  })
})

describe("mostWidth", () => {
  it("leaves the page and the least width of the other panels", () => {
    expect(mostWidth(1400, [thread, chat], "chat")).toBe(480)
    expect(mostWidth(1400, [chat], "chat")).toBe(840)
  })
})
