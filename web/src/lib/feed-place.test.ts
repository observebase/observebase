import { describe, expect, it } from "vitest"

import { feedPlace, showFeedPlace } from "./feed-place"

function feed(heights: number[], view: number) {
  const scroller = document.createElement("div")
  const list = document.createElement("div")
  scroller.append(list)
  let total = 0
  for (const height of heights) {
    const top = total
    total += height
    const item = document.createElement("div")
    item.getBoundingClientRect = () =>
      new DOMRect(0, top - scroller.scrollTop, 100, height)
    list.append(item)
  }
  Object.defineProperties(scroller, {
    scrollHeight: { value: total },
    clientHeight: { value: view },
  })
  return { scroller, list }
}

describe("feed place", () => {
  it("finds the same words after the feed is laid out at another width", () => {
    const wide = feed([100, 200, 400, 600], 300)
    wide.scroller.scrollTop = 200
    const place = feedPlace(wide.scroller, wide.list)
    expect(place).toEqual({ index: 1, into: 0.5 })
    const thin = feed([200, 400, 800, 1200], 300)
    showFeedPlace(thin.scroller, thin.list, place)
    expect(thin.scroller.scrollTop).toBe(400)
  })

  it("stays at the end when the person was at the end", () => {
    const wide = feed([100, 200, 400], 300)
    wide.scroller.scrollTop = 390
    const place = feedPlace(wide.scroller, wide.list)
    expect(place).toBe("end")
    const thin = feed([200, 400, 800], 300)
    showFeedPlace(thin.scroller, thin.list, place)
    expect(thin.scroller.scrollTop).toBe(1400)
  })
})
