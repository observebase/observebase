import type { JSONContent } from "@tiptap/core"
import Document from "@tiptap/extension-document"
import { MarkdownManager } from "@tiptap/markdown"
import remarkGfm from "remark-gfm"
import remarkParse from "remark-parse"
import { unified } from "unified"

import { escapePlainWords } from "./plain-words"
import { textExtensions } from "./text-extensions"

const parser = unified().use(remarkParse).use(remarkGfm)
const writer = new MarkdownManager({
  extensions: [Document, ...textExtensions],
})
Object.assign(writer, { encodeTextForMarkdown: (text: string) => text })

type Tree = {
  type: string
  children?: readonly Tree[]
  position?: unknown
  spread?: boolean | null | undefined
}

function withoutPosition(node: Tree): Tree {
  const { children, ...rest } = node
  delete rest.position
  return children === undefined
    ? rest
    : { ...rest, children: children.map(withoutPosition) }
}

function shapeOf(node: Tree): string {
  return JSON.stringify(withoutPosition(node))
}

function shapesOf(markdown: string): string[] {
  return parser.parse(markdown).children.map(shapeOf)
}

export function sameMeaning(a: string, b: string): boolean {
  return shapesOf(a).join() === shapesOf(b).join()
}

export function writeNodes(nodes: JSONContent[]): string {
  return writer
    .serialize({
      type: "doc",
      content: nodes.map((node) => escapePlainWords(node)),
    })
    .replace(/^\n+|\n+$/g, "")
}

const listTypes = new Set([
  "bulletList",
  "orderedList",
  "taskList",
  "listItem",
  "taskItem",
])

function spacingsOf(node: Tree): boolean[] {
  const own =
    node.type === "list" || node.type === "listItem"
      ? [node.spread === true]
      : []
  return [...own, ...(node.children ?? []).flatMap(spacingsOf)]
}

function withSpacing(node: JSONContent, spacings: boolean[]): JSONContent {
  const spread = listTypes.has(node.type ?? "") && spacings.shift() === true
  const content = node.content?.map((child) => withSpacing(child, spacings))
  return {
    ...node,
    ...(spread ? { attrs: { ...node.attrs, spread } } : {}),
    ...(content === undefined ? {} : { content }),
  }
}

type Piece = {
  source: string
  gap: string
  node: JSONContent | null
}

export type SplitText = { lead: string; pieces: Piece[]; tail: string }

export function splitText(markdown: string): SplitText {
  const { children } = parser.parse(markdown)
  const spans = children.map(({ position }) => ({
    start: position?.start.offset ?? 0,
    end: position?.end.offset ?? 0,
  }))
  const shapes = children.map(shapeOf)
  const readsBeyondItself = children.some(
    ({ type }) => type === "definition" || type === "footnoteDefinition"
  )

  function editable(index: number, source: string): JSONContent | null {
    const child = children[index]
    const parsed = writer.parse(source).content ?? []
    const [first] = parsed
    if (child === undefined || first === undefined || parsed.length > 1) {
      return null
    }
    const node = withSpacing(first, spacingsOf(child))
    const from = readsBeyondItself ? 0 : Math.max(0, index - 1)
    const to = readsBeyondItself ? children.length : index + 2
    const before = markdown.slice(spans[from]?.start, spans[index]?.start)
    const after = markdown.slice(
      spans[index]?.end,
      spans.slice(from, to).at(-1)?.end
    )
    const written = shapesOf(before + writeNodes([node]) + after)
    return written.join() === shapes.slice(from, to).join() ? node : null
  }

  const pieces = spans.map(({ start, end }, index) => {
    const source = markdown.slice(start, end)
    return {
      source,
      gap: index === 0 ? "" : markdown.slice(spans[index - 1]?.end, start),
      node: editable(index, source),
    }
  })
  return {
    lead: markdown.slice(0, spans[0]?.start ?? 0),
    pieces,
    tail: markdown.slice(spans.at(-1)?.end ?? 0),
  }
}
