import type { Plugin } from "unified"

type Point = { line: number; column: number; offset?: number | undefined }

export type MarkdownNode = {
  type: string
  value?: string
  url?: string | null
  lang?: string | null
  alt?: string | null
  title?: string | null
  identifier?: string
  position?: { start: Point; end: Point } | undefined
  children?: MarkdownNode[]
}

const holdsBlocks = new Set([
  "root",
  "blockquote",
  "listItem",
  "footnoteDefinition",
])

const references = new Set([
  "linkReference",
  "imageReference",
  "footnoteReference",
])
const linkTarget = /^(?:https?:|mailto:|\/|#)/i

function referencesIn(tree: MarkdownNode): Set<string> {
  const found = new Set<string>()
  const visit = (node: MarkdownNode) => {
    if (references.has(node.type)) found.add(node.identifier ?? "")
    node.children?.forEach(visit)
  }
  visit(tree)
  return found
}

function wouldVanish(node: MarkdownNode, used: Set<string>): boolean {
  if (node.type === "footnoteDefinition")
    return !used.has(node.identifier ?? "")
  if (node.type !== "definition") return false
  return !used.has(node.identifier ?? "") || !linkTarget.test(node.url ?? "")
}

export const literalMarkup: Plugin<[], MarkdownNode> = () => (tree, file) => {
  const source = String(file)
  const used = referencesIn(tree)
  const literal = (node: MarkdownNode): string | null => {
    if (node.type === "html") return node.value ?? ""
    if (!wouldVanish(node, used)) return null
    return source.slice(
      node.position?.start.offset ?? 0,
      node.position?.end.offset ?? 0
    )
  }
  const visit = (node: MarkdownNode) => {
    if (node.children === undefined) return
    node.children = node.children.map((child): MarkdownNode => {
      const value = literal(child)
      if (value === null) {
        visit(child)
        return child
      }
      const text = { type: "text", value }
      return holdsBlocks.has(node.type)
        ? { type: "paragraph", children: [text] }
        : text
    })
  }
  visit(tree)
}
