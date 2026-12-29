import type { Plugin } from "unified"

import type { HastElement, HastRoot } from "@/panels/text/html"

export type FigurePart = { text: string; exact?: string }

const longDecimal = /(?<![\w.])\d+\.\d{4,}(?!\d|\.\d)/g
const keepsItsDigits = ["code", "pre", "a"]

const floatNoise = 1e-9

function hidesADifference(value: number, short: number): boolean {
  return Number.isInteger(short) && Math.abs(value - short) > floatNoise * value
}

function rounded(exact: string): string {
  const value = Number(exact)
  const short = String(
    Number(value >= 1 ? value.toFixed(2) : value.toPrecision(3))
  )
  if (short.includes("e")) return exact
  return hidesADifference(value, Number(short)) ? exact : short
}

export function figureParts(text: string): FigurePart[] {
  const parts: FigurePart[] = []
  let at = 0
  for (const match of text.matchAll(longDecimal)) {
    const [exact] = match
    const short = rounded(exact)
    if (short === exact) continue
    if (match.index > at) parts.push({ text: text.slice(at, match.index) })
    parts.push({ text: short, exact })
    at = match.index + exact.length
  }
  if (at < text.length) parts.push({ text: text.slice(at) })
  return parts
}

export type PagePart = { text: string; href?: string }

const observationPath =
  /\[([^\]\n]+)\]\((\/o\/[0-9a-f-]{36})\)|(?<![\w/.:])(\/o\/[0-9a-f-]{36})(?![\w/-])/g

export function pageParts(text: string): PagePart[] {
  const parts: PagePart[] = []
  let at = 0
  for (const match of text.matchAll(observationPath)) {
    const [whole, title, titled, bare] = match
    const href = titled ?? bare
    if (href === undefined) continue
    if (match.index > at) parts.push({ text: text.slice(at, match.index) })
    parts.push({ text: title ?? "observation", href })
    at = match.index + whole.length
  }
  if (at < text.length) parts.push({ text: text.slice(at) })
  return parts
}

type Child = HastElement["children"][number]

function readable(child: Child): Child[] {
  if (child.type === "element") {
    if (!keepsItsDigits.includes(child.tagName)) {
      child.children = child.children.flatMap(readable)
    }
    return [child]
  }
  if (child.type !== "text") return [child]
  return pageParts(child.value).flatMap((page): Child[] =>
    page.href === undefined
      ? figures(page.text)
      : [
          {
            type: "element",
            tagName: "a",
            properties: { href: page.href },
            children: [{ type: "text", value: page.text }],
          },
        ]
  )
}

function figures(value: string): Child[] {
  return figureParts(value).map((part) => {
    const text: Child = { type: "text", value: part.text }
    if (part.exact === undefined) return text
    return {
      type: "element",
      tagName: "span",
      properties: { title: part.exact },
      children: [text],
    }
  })
}

export const readableFigures: Plugin<[], HastRoot> = () => (tree) => {
  for (const child of tree.children) {
    if (child.type === "element") readable(child)
  }
}
