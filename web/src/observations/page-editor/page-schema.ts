import { Node } from "@tiptap/core"

export const PageDocument = Node.create({
  name: "doc",
  topNode: true,
  content: "row+",
})

const rowAttributes = () => ({
  id: { default: null },
  width: { default: "full" },
  height: { default: null },
})

export const TextRow = Node.create({
  name: "textRow",
  group: "row",
  content: "block+",
  selectable: false,
  addAttributes: () => ({ ...rowAttributes(), staysAlone: { default: false } }),
  parseHTML: () => [{ tag: "section[data-text-row]" }],
  renderHTML: () => ["section", { "data-text-row": "" }, 0],
})

export const ObjectRow = Node.create({
  name: "objectRow",
  group: "row",
  atom: true,
  draggable: false,
  addAttributes: rowAttributes,
  parseHTML: () => [{ tag: "section[data-object-row]" }],
  renderHTML: () => ["section", { "data-object-row": "" }],
})

export const RawMarkdown = Node.create({
  name: "rawMarkdown",
  group: "block",
  atom: true,
  addAttributes: () => ({
    source: { default: "" },
    agent: { default: true },
  }),
  parseHTML: () => [{ tag: "div[data-raw-markdown]" }],
  renderHTML: () => ["div", { "data-raw-markdown": "" }],
  renderMarkdown: (node) => String(node.attrs?.source),
})
