import type { JSONContent } from "@tiptap/core"
import remarkGfm from "remark-gfm"
import remarkParse from "remark-parse"
import { unified } from "unified"

const parser = unified().use(remarkParse).use(remarkGfm)

const maybeAddress =
  /(?<![a-z])https?:\/\/[^\s<]+|(?<![^\s(*_[\]~])www\.[^\s<]+/gi
const formatting = /[\\`*[\]~]|(?<![\p{L}\p{N}])_|_(?![\p{L}\p{N}])/gu
const entity = /&(?=#?[a-z\d]+;)/gi
const tag = /<(?=[a-z/!?]|$)/gi
const lineMarker =
  /^(\d{1,9})(?=[.)](?:\s|$))|^(?=(?:[-+]|#{1,6})(?:\s|$)|>|[-=:|][-=:|\s]*$)/
const headingEnd = /(^|[ \t])(#+[ \t]*)$/
const beforeAddress = /(?:^|[\s(])$/
const afterAddress = /^[.,:;!?)]*(?:\s|$)/

export function addressAtStart(
  text: string
): { url: string; length: number } | null {
  const [block] = parser.parse(text).children
  const first = block?.type === "paragraph" ? block.children[0] : undefined
  const start = first?.position?.start.offset
  const end = first?.position?.end.offset
  return first?.type === "link" && start === 0 && end !== undefined
    ? { url: first.url, length: end }
    : null
}

function escaped(words: string): string {
  return words
    .replace(formatting, "\\$&")
    .replace(entity, "&amp;")
    .replace(tag, "&lt;")
}

function escapedAroundAddresses(text: string): string {
  let written = ""
  let done = 0
  for (const { 0: found, index } of text.matchAll(maybeAddress)) {
    if (addressAtStart(found) === null) continue
    written += escaped(text.slice(done, index)) + found.replace(/>$/, "&gt;")
    done = index + found.length
  }
  return written + escaped(text.slice(done))
}

function escapedLineStart(line: string): string {
  return line.replace(/^[ \t]+/, "").replace(lineMarker, "$1\\")
}

function hasMark(node: JSONContent, type: string): boolean {
  return node.marks?.some((mark) => mark.type === type) === true
}

function lineText(nodes: readonly JSONContent[]): string {
  return nodes
    .map(({ type, text }) => (type === "hardBreak" ? "\n" : (text ?? "\uFFFC")))
    .join("")
}

function isBareAddress(line: readonly JSONContent[], index: number): boolean {
  const { text = "", marks = [] } = line[index] ?? {}
  const link = marks.find(({ type }) => type === "link")
  if (link === undefined || Boolean(link.attrs?.title)) return false
  const address = addressAtStart(text)
  return (
    address?.length === text.length &&
    address.url === link.attrs?.href &&
    beforeAddress.test(lineText(line.slice(0, index))) &&
    afterAddress.test(lineText(line.slice(index + 1)))
  )
}

function escapedLine(
  line: readonly JSONContent[],
  block: "paragraph" | "heading" | "cell"
): JSONContent[] {
  return line.map((node, index) => {
    const { text, marks = [] } = node
    if (text === undefined || hasMark(node, "code")) return node
    if (isBareAddress(line, index)) {
      return { ...node, marks: marks.filter(({ type }) => type !== "link") }
    }
    const written = escapedAroundAddresses(text)
    if (block === "heading" && index === line.length - 1) {
      return { ...node, text: written.replace(headingEnd, "$1\\$2") }
    }
    if (block !== "paragraph" || marks.length > 0) {
      return { ...node, text: written }
    }
    const startsLine = index === 0 || line[index - 1]?.type === "hardBreak"
    const lines = written
      .split("\n")
      .map((each, at) => (at > 0 || startsLine ? escapedLineStart(each) : each))
    return { ...node, text: lines.join("\n") }
  })
}

export function escapePlainWords(
  node: JSONContent,
  inTable = false
): JSONContent {
  const { type, content } = node
  if (content === undefined || type === "codeBlock") return node
  if (type === "heading") {
    return { ...node, content: escapedLine(content, "heading") }
  }
  if (type === "paragraph") {
    return {
      ...node,
      content: escapedLine(content, inTable ? "cell" : "paragraph"),
    }
  }
  return {
    ...node,
    content: content.map((child) =>
      escapePlainWords(child, inTable || type === "table")
    ),
  }
}
