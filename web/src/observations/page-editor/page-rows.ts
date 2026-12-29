import type { JSONContent } from "@tiptap/core"
import type { Node, Schema } from "@tiptap/pm/model"

import { isOneOf } from "@/lib/parse"

import { widthSteps, type BlockWidth } from "../block-rows"
import type { Block } from "../queries"
import { sameMeaning, splitText, writeNodes } from "./source"

type Origin = { row: string; index: number; gap: string; source: string }

type LoadedText = { lead: string; tail: string; nodes: Node[] }

export function markdownOf(block: Pick<Block, "body">): string {
  return typeof block.body.markdown === "string" ? block.body.markdown : ""
}

export function holdsText(
  block: Pick<Block, "kind" | "state" | "allowed_actions">
): boolean {
  return (
    block.kind === "text" &&
    block.state === "live" &&
    block.allowed_actions.includes("update")
  )
}

export function isTextRow(row: Node): boolean {
  return row.type.name === "textRow"
}

export function rowIdOf(row: Node): string {
  return String(row.attrs.id)
}

export function widthOf(row: Node): BlockWidth {
  const width: unknown = row.attrs.width
  return isOneOf(widthSteps, width) ? width : "full"
}

export function heightOf(row: Node): number | null {
  const height: unknown = row.attrs.height
  return typeof height === "number" ? height : null
}

function jsonOf(node: Node): JSONContent {
  // eslint-disable-next-line @typescript-eslint/no-unsafe-assignment -- ProseMirror types a node's JSON as any
  const json: JSONContent = node.toJSON()
  return json
}

export function isEmptyParagraph(node: Node): boolean {
  return node.type.name === "paragraph" && node.content.size === 0
}

export function isBlank(row: Node): boolean {
  return isTextRow(row) && row.children.every(isEmptyParagraph)
}

export class PageText {
  private readonly origins = new WeakMap<Node, Origin>()
  private readonly loaded = new Map<string, LoadedText>()
  private readonly written = new WeakMap<Node, string>()

  private readonly schema: Schema

  constructor(schema: Schema) {
    this.schema = schema
  }

  rowFor(block: Block, id: string): Node {
    const attrs = { id, width: block.width, height: block.height }
    if (!holdsText(block)) return this.schema.node("objectRow", attrs)
    return this.schema.node(
      "textRow",
      { ...attrs, staysAlone: block.run_id !== null },
      this.nodesFor(id, markdownOf(block), block.agent_text)
    )
  }

  blankRow(id: string): Node {
    return this.schema.node("textRow", { id }, [this.schema.node("paragraph")])
  }

  piecesFor(id: string, markdown: string, agent: boolean): Node[] {
    return this.load(`${id}/source`, markdown, agent).nodes
  }

  private nodesFor(id: string, markdown: string, agent: boolean): Node[] {
    const loaded = this.load(id, markdown, agent)
    this.loaded.set(id, loaded)
    return loaded.nodes.length === 0
      ? [this.schema.node("paragraph")]
      : loaded.nodes
  }

  private load(id: string, markdown: string, agent: boolean): LoadedText {
    const { lead, pieces, tail } = splitText(markdown)
    const nodes = pieces.map(({ source, gap, node }, index) => {
      const loaded =
        node === null
          ? this.schema.node("rawMarkdown", { source, agent })
          : this.schema.nodeFromJSON(node)
      loaded.check()
      this.origins.set(loaded, { row: id, index, gap, source })
      return loaded
    })
    return { lead, tail, nodes }
  }

  markdownOf(row: Node): string {
    const known = this.written.get(row)
    if (known !== undefined) return known
    const markdown = this.write(row)
    this.written.set(row, markdown)
    return markdown
  }

  private write(row: Node): string {
    const loaded = this.loaded.get(rowIdOf(row))
    const used = new Set<Node>()
    const parts = row.children
      .filter((node) => !isEmptyParagraph(node))
      .map((node) => {
        const original = this.origins.has(node)
          ? node
          : loaded?.nodes.find((each) => !used.has(each) && each.eq(node))
        if (original !== undefined) used.add(original)
        const origin =
          original === undefined ? undefined : this.origins.get(original)
        return { text: origin?.source ?? writeNodes([jsonOf(node)]), origin }
      })
    if (parts.length === 0) return ""
    const inPlace = loaded?.nodes.length === parts.length ? loaded.nodes : []
    const spaced = parts
      .map(({ text, origin }, index) => {
        if (index === 0) return text
        const above = parts[index - 1]?.origin
        const follows =
          origin !== undefined &&
          above?.row === origin.row &&
          above.index === origin.index - 1
        const slot = inPlace[index]
        const placed = slot === undefined ? undefined : this.origins.get(slot)
        const gap = follows ? origin.gap : placed?.gap
        return (gap ?? "\n\n") + text
      })
      .join("")
    const apart = parts.map(({ text }) => text).join("\n\n")
    const body = sameMeaning(spaced, apart) ? spaced : apart
    return (loaded?.lead ?? "") + body + (loaded?.tail ?? "")
  }
}
