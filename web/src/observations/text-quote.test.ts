import { afterEach, describe, expect, it, vi } from "vitest"

import { must } from "@/panels/must"

import {
  findQuotes,
  quoteOf,
  rangeRect,
  textAnchor,
  textAnchors,
} from "./text-quote"

function el(
  tag: string,
  attributes: Record<string, string>,
  ...children: (Node | string)[]
): HTMLElement {
  const element = document.createElement(tag)
  for (const [name, value] of Object.entries(attributes)) {
    element.setAttribute(name, value)
  }
  element.append(...children)
  return element
}

function root(...children: (Node | string)[]): HTMLElement {
  const element = el("div", {}, ...children)
  document.body.append(element)
  return element
}

function box(
  left: number,
  top: number,
  width: number,
  height: number
): DOMRect {
  return {
    left,
    top,
    width,
    height,
    x: left,
    y: top,
    right: left + width,
    bottom: top + height,
    toJSON: () => ({}),
  }
}

afterEach(() => {
  document.body.replaceChildren()
  vi.restoreAllMocks()
})

describe("text quotes", () => {
  it("quotes a selection on one line", () => {
    expect(quoteOf("  latency \n doubled\t after ")).toBe(
      "latency doubled after"
    )
  })

  it("anchors a quote at a share of the block", () => {
    expect(
      textAnchor("doubled", { x: 50, y: 25 }, { width: 100, height: 100 })
    ).toEqual({
      kind: "text",
      pos: { x: 0.5, y: 0.25 },
      quote: "doubled",
    })
  })

  it("finds every place a quote appears, across elements and line breaks", () => {
    const element = root(
      el("p", {}, "Latency ", el("b", {}, "dou"), "bled."),
      el("p", {}, "Latency\n doubled again")
    )
    const found = findQuotes(element, "Latency doubled")
    expect(found.map((range) => range.toString())).toEqual([
      "Latency doubled",
      "Latency\n doubled",
    ])
    expect(findQuotes(element, "   ")).toEqual([])
    expect(findQuotes(element, "missing")).toEqual([])
  })

  it("measures a quote against its root, and skips one with no size", () => {
    const element = root(el("p", {}, "Latency doubled"))
    const range = must(findQuotes(element, "doubled")[0])
    vi.spyOn(element, "getBoundingClientRect").mockReturnValue(
      box(10, 20, 300, 100)
    )
    vi.spyOn(range, "getClientRects").mockReturnValue([
      box(40, 60, 50, 12),
    ] as unknown as DOMRectList)
    expect(rangeRect(range, element)).toEqual({
      x: 30,
      y: 40,
      width: 50,
      height: 12,
    })
    vi.spyOn(range, "getClientRects").mockReturnValue(
      [] as unknown as DOMRectList
    )
    vi.spyOn(range, "getBoundingClientRect").mockReturnValue(box(0, 0, 0, 0))
    expect(rangeRect(range, element)).toBeNull()
  })

  it("places a text anchor at the copy of its quote nearest where it was made", () => {
    const text = el("p", {}, "doubled, then doubled")
    const canvas = el("div", { "data-canvas-surface": "" }, text)
    root(canvas)
    Object.defineProperty(canvas, "offsetWidth", { value: 200 })
    Object.defineProperty(canvas, "offsetHeight", { value: 100 })
    vi.spyOn(canvas, "getBoundingClientRect").mockReturnValue(
      box(0, 0, 200, 100)
    )
    const rects = [box(10, 10, 40, 10), box(120, 10, 40, 10)]
    let next = 0
    vi.spyOn(Range.prototype, "getClientRects").mockImplementation(
      () => [rects[next++ % 2]] as unknown as DOMRectList
    )
    const locate = must(textAnchors.locate)
    const layout = { root: text, markdown: "" } as never
    expect(
      locate(layout, {
        kind: "text",
        pos: { x: 0.6, y: 0.2 },
        quote: "doubled",
      })
    ).toEqual({ x: 120, y: 10, width: 40, height: 10 })
    expect(
      locate(layout, { kind: "text", pos: { x: 0, y: 0 }, quote: "absent" })
    ).toBeNull()
    expect(locate(layout, { kind: "text", pos: { x: 0, y: 0 } })).toBeNull()
    expect(textAnchors.hitTest(layout, { x: 0, y: 0 })).toBeNull()
  })
})
