import remarkGfm from "remark-gfm"
import remarkParse from "remark-parse"
import { unified } from "unified"

type Range = { from: number; to: number }

export type LineLook =
  "code" | "fence" | "fence-end" | "quote" | "heading" | "table"

export type MarkdownMark = Range &
  (
    | { kind: "words"; className: string }
    | { kind: "hidden"; shownInside: Range }
    | { kind: "prefix"; label: string | null; depth: number }
    | { kind: "item"; depth: number }
    | { kind: "line"; look: LineLook; level: number }
  )

export type CodeRange = Range & {
  fence: string
  closed: boolean
  language: string
  code: Range
}

export type MarkdownMarks = { marks: MarkdownMark[]; codes: CodeRange[] }

type Point = { offset?: number | undefined }
type Tree = {
  type: string
  children?: Tree[]
  position?: { start: Point; end: Point } | undefined
  value?: string
  depth?: number | undefined
  ordered?: boolean | null | undefined
  start?: number | null | undefined
  checked?: boolean | null | undefined
  lang?: string | null | undefined
}

const parser = unified().use(remarkParse).use(remarkGfm)

const wordClasses: Record<string, string> = {
  strong: "font-semibold",
  emphasis: "italic",
  delete: "line-through",
  link: "text-primary underline underline-offset-2",
}

const inlineCodeClass =
  "rounded-chip bg-muted px-1 py-px font-mono text-[0.9em]"
const itemPrefix = /^[ \t]*(?:[-*+]|\d{1,9}[.)])[ \t]+(?:\[[ xX]\][ \t]+)?/
const quotePrefix = /^[ \t]*(?:>[ \t]?)+/
const headingPrefix = /^#{1,6}[ \t]+/
const openingFence = /^(`{3,}|~{3,})/

function rangeOf(node: Tree | undefined): Range | null {
  const from = node?.position?.start.offset
  const to = node?.position?.end.offset
  return from === undefined || to === undefined ? null : { from, to }
}

function lineStart(text: string, at: number): number {
  return text.lastIndexOf("\n", at - 1) + 1
}

function lineEnd(text: string, at: number): number {
  const end = text.indexOf("\n", at)
  return end < 0 ? text.length : end
}

function linesOf(text: string, { from, to }: Range): Range[] {
  const lines: Range[] = []
  let at = lineStart(text, from)
  while (at <= to) {
    const end = lineEnd(text, at)
    lines.push({ from: at, to: end })
    at = end + 1
  }
  return lines
}

function codeRange(text: string, node: Tree, whole: Range): CodeRange | null {
  const fence = openingFence.exec(text.slice(whole.from, whole.to))?.[1]
  if (fence === undefined) return null
  const opening = lineEnd(text, whole.from)
  const lastLine = lineStart(text, whole.to)
  const last = text.slice(lastLine, whole.to).trim()
  const closed =
    lastLine > whole.from &&
    last.length >= fence.length &&
    last === fence.charAt(0).repeat(last.length)
  const from = Math.min(opening + 1, whole.to)
  const to = closed ? Math.max(from, lastLine - 1) : whole.to
  return {
    ...whole,
    fence,
    closed,
    language: node.lang ?? "",
    code: { from, to },
  }
}

export function markdownMarks(text: string): MarkdownMarks {
  const marks: MarkdownMark[] = []
  const codes: CodeRange[] = []

  function hide(range: Range, shownInside: Range) {
    if (range.from >= range.to) return
    if (text.slice(range.from, range.to).includes("\n")) return
    marks.push({ kind: "hidden", ...range, shownInside })
  }

  function words(node: Tree, whole: Range, className: string) {
    const first = rangeOf(node.children?.[0])
    const last = rangeOf(node.children?.at(-1))
    if (first === null || last === null) return
    marks.push({ kind: "words", from: first.from, to: last.to, className })
    hide({ from: whole.from, to: first.from }, whole)
    hide({ from: last.to, to: whole.to }, whole)
  }

  function inlineCode(whole: Range) {
    const ticks = /^`+/.exec(text.slice(whole.from))?.[0].length ?? 0
    const inside = { from: whole.from + ticks, to: whole.to - ticks }
    marks.push({ kind: "words", ...inside, className: inlineCodeClass })
    hide({ from: whole.from, to: inside.from }, whole)
    hide({ from: inside.to, to: whole.to }, whole)
  }

  function lines(whole: Range, look: LineLook, level = 0) {
    for (const line of linesOf(text, whole)) {
      marks.push({ kind: "line", ...line, look, level })
    }
  }

  function heading(node: Tree, whole: Range) {
    const prefix = headingPrefix.exec(text.slice(whole.from, whole.to))?.[0]
    if (prefix === undefined || node.children?.length === 0) return
    lines(whole, "heading", node.depth ?? 1)
    marks.push({
      kind: "prefix",
      from: whole.from,
      to: whole.from + prefix.length,
      label: null,
      depth: 0,
    })
  }

  function quote(whole: Range) {
    for (const line of linesOf(text, whole)) {
      marks.push({ kind: "line", ...line, look: "quote", level: 0 })
      const prefix = quotePrefix.exec(text.slice(line.from, line.to))?.[0]
      if (prefix === undefined) continue
      marks.push({
        kind: "prefix",
        from: line.from,
        to: line.from + prefix.length,
        label: null,
        depth: 0,
      })
    }
  }

  function list(node: Tree, depth: number) {
    node.children?.forEach((item, index) => {
      const whole = rangeOf(item)
      if (whole === null) return
      const from = lineStart(text, whole.from)
      const prefix = itemPrefix.exec(text.slice(from, lineEnd(text, from)))?.[0]
      if (prefix === undefined || from + prefix.length <= whole.from) return
      const label =
        typeof item.checked === "boolean"
          ? item.checked
            ? "☑"
            : "☐"
          : node.ordered === true
            ? `${(node.start ?? 1) + index}.`
            : "•"
      marks.push({ kind: "item", from, to: from, depth })
      marks.push({
        kind: "prefix",
        from,
        to: from + prefix.length,
        label,
        depth,
      })
    })
  }

  function code(node: Tree, whole: Range) {
    const found = codeRange(text, node, whole)
    if (found === null) {
      lines(whole, "code")
      return
    }
    codes.push(found)
    const [opening, ...rest] = linesOf(text, whole)
    const closing = found.closed ? rest.pop() : undefined
    if (opening !== undefined) {
      marks.push({ kind: "line", ...opening, look: "fence", level: 0 })
    }
    if (closing !== undefined) {
      marks.push({ kind: "line", ...closing, look: "fence-end", level: 0 })
    }
    for (const line of rest) {
      marks.push({ kind: "line", ...line, look: "code", level: 0 })
    }
    if (opening !== undefined && found.closed) {
      hide({ from: whole.from, to: whole.from + found.fence.length }, opening)
    }
    if (closing !== undefined) hide(closing, closing)
  }

  function visit(node: Tree, listDepth: number, quoted: boolean) {
    const whole = rangeOf(node)
    if (whole === null) return
    const className = wordClasses[node.type]
    if (className !== undefined) words(node, whole, className)
    else if (node.type === "inlineCode") inlineCode(whole)
    else if (node.type === "heading") heading(node, whole)
    else if (node.type === "blockquote" && !quoted) quote(whole)
    else if (node.type === "code") code(node, whole)
    else if (node.type === "table") lines(whole, "table")
    else if (node.type === "list") list(node, listDepth + 1)
    const depth = node.type === "list" ? listDepth + 1 : listDepth
    node.children?.forEach((child) =>
      visit(child, depth, quoted || node.type === "blockquote")
    )
  }

  visit(parser.parse(text), 0, false)
  return { marks, codes }
}
