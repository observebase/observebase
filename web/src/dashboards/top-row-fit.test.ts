import { describe, expect, it } from "vitest"

import {
  inMenuOrder,
  menuOrder,
  nextStep,
  remeasured,
  stepAt,
  stepCount,
  type FitWidths,
} from "./top-row-fit"

const roomy = 0
const snug = 1
const tight = 2

describe("nextStep", () => {
  it("keeps every label while the tools fit", () => {
    expect(nextStep(roomy, 3, 800, { [roomy]: 778 })).toBe(roomy)
    expect(nextStep(roomy, 3, 800, {})).toBe(roomy)
  })

  it("drops a step of labels when a count makes the tools wrap", () => {
    expect(nextStep(roomy, 3, 772, { [roomy]: 803 })).toBe(snug)
    expect(nextStep(snug, 3, 772, { [roomy]: 803, [snug]: 790 })).toBe(tight)
  })

  it("moves a tool into the menu only after every label is an icon", () => {
    const needed = { [roomy]: 900, [snug]: 820, [tight]: 640 }
    expect(nextStep(tight, 6, 500, needed)).toBe(3)
    expect(nextStep(3, 6, 500, { ...needed, 3: 600 })).toBe(4)
    expect(nextStep(4, 6, 500, { ...needed, 3: 600, 4: 470 })).toBe(4)
  })

  it("stays at the last step when even that does not fit", () => {
    expect(nextStep(tight, 3, 400, { [tight]: 600 })).toBe(tight)
    expect(nextStep(5, 6, 200, { 5: 300 })).toBe(5)
  })

  it("settles without flicker when hiding labels makes the room", () => {
    const widthAt = [803, 740, 650]
    let step = nextStep(roomy, 3, 772, {})
    let needed: FitWidths = {}
    const seen: number[] = []
    for (let pass = 0; pass < 6; pass++) {
      needed = remeasured(needed, step, widthAt[step] ?? 0)
      step = nextStep(step, 3, 772, needed)
      seen.push(step)
    }
    expect(seen).toEqual([snug, snug, snug, snug, snug, snug])
  })

  it("settles on the fewest tools in the menu that make the row fit", () => {
    const widthAt = [900, 820, 640, 600, 466, 430, 380]
    let step = roomy
    let needed: FitWidths = {}
    for (let pass = 0; pass < 12; pass++) {
      needed = remeasured(needed, step, widthAt[step] ?? 0)
      step = nextStep(step, widthAt.length, 498, needed)
    }
    expect(step).toBe(4)
  })

  it("compares a roomier step by its full width, not the room the next step left", () => {
    expect(nextStep(snug, 3, 772, { [roomy]: 803, [snug]: 700 })).toBe(snug)
    expect(nextStep(4, 6, 500, { 3: 520, 4: 430 })).toBe(4)
  })

  it("gives the tools and labels back once a roomier width fits again", () => {
    const needed = { [roomy]: 803, [snug]: 760, [tight]: 600, 3: 560 }
    expect(nextStep(3, 6, 900, needed)).toBe(roomy)
    expect(nextStep(3, 6, 780, needed)).toBe(snug)
    expect(nextStep(3, 6, 600, needed)).toBe(tight)
  })

  it("does not wrap over a fraction of a pixel", () => {
    expect(nextStep(roomy, 3, 772, { [roomy]: 772.4 })).toBe(roomy)
  })
})

describe("remeasured", () => {
  it("moves every known width by what the shown one grew, as a count does", () => {
    expect(remeasured({ [roomy]: 803, [snug]: 760 }, snug, 735)).toEqual({
      [roomy]: 778,
      [snug]: 735,
    })
  })

  it("records the first width it sees", () => {
    expect(remeasured({}, roomy, 778)).toEqual({ [roomy]: 778 })
  })
})

describe("the menu order", () => {
  it("moves the pin first and the proposals last", () => {
    expect(menuOrder).toEqual(["pin", "share", "proposals"])
  })

  it("never offers the time range, refresh, More, Activity or the bell", () => {
    expect(
      inMenuOrder(["time", "refresh", "more", "activity", "inbox"])
    ).toEqual([])
  })

  it("orders the tools a row has by the menu order, not the row's order", () => {
    expect(
      inMenuOrder(["time", "share", "activity", "proposals", "pin", "more"])
    ).toEqual(["pin", "share", "proposals"])
  })
})

describe("stepAt", () => {
  const movable = inMenuOrder(["pin", "share", "proposals"])
  const title = { hideViews: false, collapseCrumbs: false, shortVersion: false }

  it("gives way in the title first: the views, then the crumbs, then the version", () => {
    expect(stepAt(0, movable)).toEqual({ ...title, fit: "roomy", moved: [] })
    expect(stepAt(1, movable)).toEqual({
      ...title,
      hideViews: true,
      fit: "roomy",
      moved: [],
    })
    expect(stepAt(2, movable)).toEqual({
      hideViews: true,
      collapseCrumbs: true,
      shortVersion: false,
      fit: "roomy",
      moved: [],
    })
    expect(stepAt(3, movable)).toEqual({
      hideViews: true,
      collapseCrumbs: true,
      shortVersion: true,
      fit: "roomy",
      moved: [],
    })
  })

  it("drops labels after the title and before it moves a tool", () => {
    expect(stepAt(4, movable).fit).toBe("snug")
    expect(stepAt(5, movable)).toMatchObject({ fit: "tight", moved: [] })
  })

  it("moves one more tool at each step after the icons, in the menu order", () => {
    expect(stepAt(6, movable).moved).toEqual(["pin"])
    expect(stepAt(7, movable).moved).toEqual(["pin", "share"])
    expect(stepAt(8, movable)).toMatchObject({
      shortVersion: true,
      fit: "tight",
      moved: ["pin", "share", "proposals"],
    })
  })

  it("has a step for every title step, every label step and every tool that can move", () => {
    expect(stepCount(movable)).toBe(9)
    expect(stepCount([])).toBe(6)
    expect(stepAt(12, movable).moved).toEqual(["pin", "share", "proposals"])
    expect(stepAt(-1, movable)).toEqual({ ...title, fit: "roomy", moved: [] })
  })
})
