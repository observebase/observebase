import {
  clip,
  positionOf,
  type Anchor,
  type AnchorsModule,
  type Point,
  type Rect,
  type Size,
} from "@/panels/anchors"
import { rectWithin } from "@/panels/anchor-layout"

export type TextLayout = { root: HTMLElement; markdown: string }

export function quoteOf(selected: string): string {
  return clip(selected.replace(/\s+/g, " ").trim()).trim()
}

export function textAnchor(quote: string, at: Point, body: Size): Anchor {
  return { kind: "text", pos: positionOf(at, body), quote }
}

type TextIndex = { text: string; at: { node: Text; offset: number }[] }

const space = /\s/

function indexText(root: Node): TextIndex {
  const walker = document.createTreeWalker(
    root,
    NodeFilter.SHOW_TEXT | NodeFilter.SHOW_ELEMENT,
    (node) =>
      node.nodeName === "INS"
        ? NodeFilter.FILTER_REJECT
        : NodeFilter.FILTER_ACCEPT
  )
  const index: TextIndex = { text: "", at: [] }
  for (let node = walker.nextNode(); node !== null; node = walker.nextNode()) {
    if (!(node instanceof Text)) continue
    const value = node.data
    for (let offset = 0; offset < value.length; offset += 1) {
      const char = value[offset]
      if (char === undefined || space.test(char)) continue
      index.text += char
      index.at.push({ node, offset })
    }
  }
  return index
}

function rangeOf(index: TextIndex, start: number, length: number): Range {
  const first = index.at[start]
  const last = index.at[start + length - 1]
  if (first === undefined || last === undefined) {
    throw new RangeError(`no text at ${start}+${length}`)
  }
  const range = document.createRange()
  range.setStart(first.node, first.offset)
  range.setEnd(last.node, last.offset + 1)
  return range
}

export function findQuotes(root: Node, quote: string): Range[] {
  const needle = quote.replace(/\s+/g, "")
  if (needle === "") return []
  const index = indexText(root)
  const found: Range[] = []
  for (
    let start = index.text.indexOf(needle);
    start >= 0;
    start = index.text.indexOf(needle, start + 1)
  ) {
    found.push(rangeOf(index, start, needle.length))
  }
  return found
}

export function rangeRect(range: Range, root: Element): Rect | null {
  const first = range.getClientRects()[0] ?? range.getBoundingClientRect()
  const origin = root.getBoundingClientRect()
  if (first.width === 0 && first.height === 0) return null
  return {
    x: first.left - origin.left,
    y: first.top - origin.top,
    width: first.width,
    height: first.height,
  }
}

function distance(rect: Rect, target: Point): number {
  return Math.hypot(rect.x - target.x, rect.y + rect.height - target.y)
}

function nearestQuote(
  root: HTMLElement,
  surface: HTMLElement,
  { pos, quote = "" }: Pick<Anchor, "pos" | "quote">
): { range: Range; rect: Rect | null } | null {
  const target = {
    x: pos.x * surface.offsetWidth,
    y: pos.y * surface.offsetHeight,
  }
  const away = (rect: Rect | null) =>
    rect === null ? Number.MAX_VALUE : distance(rect, target)
  const [nearest = null] = findQuotes(root, quote)
    .map((range) => ({ range, rect: rangeRect(range, surface) }))
    .toSorted((a, b) => away(a.rect) - away(b.rect))
  return nearest
}

export function quotedRange(
  surface: HTMLElement,
  anchor: Pick<Anchor, "pos" | "quote">
): Range | null {
  return nearestQuote(surface, surface, anchor)?.range ?? null
}

function locate({ root }: TextLayout, anchor: Anchor): Rect | null {
  if (anchor.kind !== "text") return null
  const surface = root.closest<HTMLElement>("[data-canvas-surface]") ?? root
  const nearest = nearestQuote(root, surface, anchor)
  if (nearest === null) return null
  return nearest.rect ?? rectWithin(root, surface)
}

export const textAnchors: AnchorsModule = {
  hitTest: () => null,
  locate: locate,
}
