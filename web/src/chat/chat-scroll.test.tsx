import { act, renderHook } from "@testing-library/react"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { useFeedKeeper } from "@/lib/feed-place"

import { useChatScroll } from "./chat-scroll"

let resized: (() => void)[] = []

class FakeResizeObserver {
  private readonly callback: () => void

  constructor(callback: () => void) {
    this.callback = callback
  }

  observe() {
    resized.push(this.callback)
  }

  disconnect() {
    resized = resized.filter((callback) => callback !== this.callback)
  }
}

function resize() {
  for (const callback of resized) callback()
}

type Box = { top: number; height: number }

function sized(element: HTMLElement, box: () => Box) {
  element.getBoundingClientRect = () => {
    const { top, height } = box()
    return new DOMRect(0, top, 600, height)
  }
}

function scroller({
  scrollHeight = 2000,
  clientHeight = 500,
}: { scrollHeight?: number; clientHeight?: number } = {}) {
  const parent = document.createElement("div")
  parent.style.overflowY = "auto"
  let top = 0
  Object.defineProperty(parent, "scrollTop", {
    get: () => top,
    set: (value: number) => {
      top = Math.max(0, Math.min(value, scrollHeight - clientHeight))
    },
    configurable: true,
  })
  Object.defineProperty(parent, "scrollHeight", {
    get: () => scrollHeight,
    configurable: true,
  })
  Object.defineProperty(parent, "clientHeight", { value: clientHeight })
  sized(parent, () => ({ top: 0, height: clientHeight }))
  const list = document.createElement("ol")
  parent.append(list)
  document.body.append(parent)
  return {
    parent,
    list,
    grow: (by: number) => {
      scrollHeight += by
    },
  }
}

function turn(list: HTMLElement, id: string, box: () => Box) {
  const item = document.createElement("li")
  item.dataset.request = id
  sized(item, box)
  list.append(item)
  return item
}

beforeEach(() => {
  resized = []
  vi.stubGlobal("ResizeObserver", FakeResizeObserver)
})

afterEach(() => {
  document.body.replaceChildren()
  vi.unstubAllGlobals()
})

describe("chat scroll", () => {
  it("opens at the end and follows new turns while pinned there", () => {
    const { parent, list, grow } = scroller()
    turn(list, "r1", () => ({ top: 100, height: 300 }))
    renderHook(() => useChatScroll({ current: list }, ""))
    expect(parent.scrollTop).toBe(1500)
    grow(400)
    turn(list, "r2", () => ({ top: 400, height: 400 }))
    resize()
    expect(parent.scrollTop).toBe(1900)
  })

  it("stops following once scrolled up and follows again at the end", () => {
    const { parent, list, grow } = scroller()
    turn(list, "r1", () => ({ top: 0, height: 300 }))
    renderHook(() => useChatScroll({ current: list }, ""))
    parent.dispatchEvent(new Event("wheel"))
    parent.scrollTop = 600
    parent.dispatchEvent(new Event("scroll"))
    parent.dispatchEvent(new Event("scroll"))
    grow(200)
    turn(list, "r2", () => ({ top: 0, height: 200 }))
    resize()
    expect(parent.scrollTop).toBe(600)
    parent.scrollTop = 1700
    parent.dispatchEvent(new Event("scroll"))
    grow(200)
    const busy = document.createElement("p")
    busy.setAttribute("aria-busy", "true")
    list.append(busy)
    resize()
    expect(parent.scrollTop).toBe(1900)
  })

  it("keeps following when the page moves up without the user scrolling", () => {
    const { parent, list, grow } = scroller()
    turn(list, "r1", () => ({ top: 0, height: 300 }))
    const { result } = renderHook(() => useChatScroll({ current: list }, ""))
    result.current.pinToEnd()
    const field = document.createElement("textarea")
    document.body.append(field)
    field.dispatchEvent(
      new KeyboardEvent("keydown", { key: "ArrowUp", bubbles: true })
    )
    parent.scrollTop = 600
    parent.dispatchEvent(new Event("scroll"))
    grow(200)
    turn(list, "r2", () => ({ top: 0, height: 200 }))
    resize()
    expect(parent.scrollTop).toBe(1700)
  })

  it("stays at the end when a click elsewhere moves the page, and lets a scroll after it through", () => {
    const { parent, list } = scroller()
    const line = turn(list, "r1", () => ({ top: 0, height: 300 }))
    renderHook(() => useChatScroll({ current: list }, ""))
    line.dispatchEvent(new Event("pointerdown", { bubbles: true }))
    line.dispatchEvent(new MouseEvent("click", { bubbles: true }))
    parent.scrollTop = 1200
    parent.dispatchEvent(new Event("scroll"))
    expect(parent.scrollTop).toBe(1500)
    parent.dispatchEvent(new Event("wheel"))
    parent.scrollTop = 1200
    parent.dispatchEvent(new Event("scroll"))
    expect(parent.scrollTop).toBe(1200)
  })

  it("stops following when the user pages up with the keyboard", () => {
    const { parent, list, grow } = scroller()
    turn(list, "r1", () => ({ top: 0, height: 300 }))
    renderHook(() => useChatScroll({ current: list }, ""))
    document.body.dispatchEvent(
      new KeyboardEvent("keydown", { key: "PageUp", bubbles: true })
    )
    parent.scrollTop = 600
    parent.dispatchEvent(new Event("scroll"))
    grow(200)
    turn(list, "r2", () => ({ top: 0, height: 200 }))
    resize()
    expect(parent.scrollTop).toBe(600)
  })

  it("scrolls a turn far below into view and leaves one already in view", () => {
    const far = scroller()
    turn(far.list, "r1", () => ({ top: 0, height: 100 }))
    turn(far.list, "r2", () => ({ top: 900, height: 100 }))
    renderHook(() => useChatScroll({ current: far.list }, "r2"))
    expect(far.parent.scrollTop).toBe(900)
    document.body.replaceChildren()
    const near = scroller()
    turn(near.list, "r1", () => ({ top: 100, height: 100 }))
    renderHook(() => useChatScroll({ current: near.list }, "r1"))
    expect(near.parent.scrollTop).toBe(0)
  })

  it("comes back to the point the person had read to, not to the open turn", () => {
    const { result } = renderHook(() => useFeedKeeper("c1"))
    const place = result.current
    const { parent, list } = scroller()
    turn(list, "r1", () => ({ top: 0 - parent.scrollTop, height: 1000 }))
    turn(list, "r2", () => ({ top: 1000 - parent.scrollTop, height: 1000 }))
    const read = () =>
      renderHook(() => useChatScroll({ current: list }, "r2", { place }))
    const first = read()
    expect(parent.scrollTop).toBe(1000)
    parent.dispatchEvent(new Event("wheel"))
    parent.scrollTop = 400
    parent.dispatchEvent(new Event("scroll"))
    first.unmount()
    parent.scrollTop = 0
    const second = read()
    expect(parent.scrollTop).toBe(400)
    second.unmount()
    place.forget()
    read()
    expect(parent.scrollTop).toBe(1000)
  })

  it("holds the point it came back to while the page settles, until the user moves", () => {
    const { result } = renderHook(() => useFeedKeeper("c1"))
    const place = result.current
    place.keep({ index: 0, into: 0.5 })
    const { parent, list } = scroller()
    let height = 800
    turn(list, "r1", () => ({ top: 100 - parent.scrollTop, height }))
    renderHook(() => useChatScroll({ current: list }, "r1", { place }))
    expect(parent.scrollTop).toBe(500)
    height = 400
    resize()
    expect(parent.scrollTop).toBe(300)
    parent.dispatchEvent(new Event("wheel"))
    height = 800
    resize()
    expect(parent.scrollTop).toBe(300)
  })

  it("does not follow growth after opening on an earlier turn until pinned", () => {
    const { parent, list, grow } = scroller()
    turn(list, "r1", () => ({ top: 900 - parent.scrollTop, height: 100 }))
    const { result } = renderHook(() => useChatScroll({ current: list }, "r1"))
    grow(300)
    resize()
    expect(parent.scrollTop).toBe(900)
    result.current.pinToEnd()
    expect(parent.scrollTop).toBe(1800)
  })

  it("keeps the turn it opened on in view while the page loads, until the user moves", () => {
    const { parent, list, grow } = scroller()
    let offset = 900
    turn(list, "r1", () => ({ top: offset - parent.scrollTop, height: 100 }))
    renderHook(() => useChatScroll({ current: list }, "r1"))
    offset = 1400
    grow(500)
    resize()
    expect(parent.scrollTop).toBe(1400)
    parent.dispatchEvent(new Event("wheel"))
    offset = 1700
    grow(300)
    resize()
    expect(parent.scrollTop).toBe(1400)
  })

  it("stops at the user's question when its answer is longer than the page", () => {
    const { parent, list, grow } = scroller()
    const question = turn(list, "q1", () => ({
      top: 1600 - parent.scrollTop,
      height: 60,
    }))
    question.dataset.own = ""
    renderHook(() => useChatScroll({ current: list }, ""))
    expect(parent.scrollTop).toBe(1500)
    grow(900)
    turn(list, "a1", () => ({ top: 1660, height: 1200 }))
    resize()
    expect(parent.scrollTop).toBe(1600)
  })

  it("goes to the end when messages follow the answer to the last question", () => {
    const { parent, list, grow } = scroller()
    const question = turn(list, "r1", () => ({ top: 100, height: 40 }))
    question.dataset.own = ""
    turn(list, "r2", () => ({ top: 140, height: 300 }))
    turn(list, "r3", () => ({ top: 440, height: 80 }))
    renderHook(() => useChatScroll({ current: list }, ""))
    grow(400)
    resize()
    expect(parent.scrollTop).toBe(1900)
  })

  it("says when the end is out of sight and goes back to it", () => {
    const { parent, list } = scroller()
    turn(list, "r1", () => ({ top: 0, height: 300 }))
    const { result } = renderHook(() => useChatScroll({ current: list }, ""))
    expect(result.current.away).toBe(false)
    parent.dispatchEvent(new Event("wheel"))
    parent.scrollTop = 600
    act(() => {
      parent.dispatchEvent(new Event("scroll"))
    })
    expect(result.current.away).toBe(true)
    result.current.pinToEnd()
    act(() => {
      parent.dispatchEvent(new Event("scroll"))
    })
    expect(parent.scrollTop).toBe(1500)
    expect(result.current.away).toBe(false)
  })

  it("does nothing without a list, a target or a scrolling parent", () => {
    const { pinToEnd } = renderHook(() => useChatScroll({ current: null }, ""))
      .result.current
    expect(() => {
      pinToEnd()
    }).not.toThrow()
    const loose = document.createElement("ol")
    document.body.append(loose)
    renderHook(() => useChatScroll({ current: loose }, ""))
    renderHook(() => useChatScroll({ current: loose }, null))
    expect(resized).toHaveLength(0)
  })
})
