import {
  Extension,
  mergeAttributes,
  Node,
  type JSONContent,
} from "@tiptap/core"
import Code from "@tiptap/extension-code"
import CodeBlock from "@tiptap/extension-code-block"
import {
  BulletList,
  ListItem,
  OrderedList,
  TaskItem,
  TaskList,
} from "@tiptap/extension-list"
import { TableKit } from "@tiptap/extension-table"
import StarterKit from "@tiptap/starter-kit"

import { safeUrl } from "@/panels/text/safe-url"

import { addressAtStart } from "./plain-words"

const mentionToken =
  /^@\[([^\]\n]*)\]\((user|mcp|service_account|agent):([0-9a-fA-F-]{36})\)/

const Mention = Node.create({
  name: "mention",
  group: "inline",
  inline: true,
  atom: true,
  addAttributes: () => ({ name: {}, token: {} }),
  parseHTML: () => [{ tag: "span[data-mention]" }],
  renderHTML: ({ node, HTMLAttributes }) => [
    "span",
    mergeAttributes(HTMLAttributes, { "data-mention": "" }),
    `@${String(node.attrs.name)}`,
  ],
  renderText: ({ node }) => `@${String(node.attrs.name)}`,
  markdownTokenName: "mention",
  markdownTokenizer: {
    name: "mention",
    level: "inline",
    start: (source) => source.indexOf("@["),
    tokenize: (source) => {
      const match = mentionToken.exec(source)
      if (match === null) return undefined
      return { type: "mention", raw: match[0], name: match[1] }
    },
  },
  parseMarkdown: (token) => ({
    type: "mention",
    attrs: { name: String(token.name), token: token.raw },
  }),
  renderMarkdown: (node) => String(node.attrs?.token),
})

const addressStart = /https?:\/\/|www\./i
const wholeAddress = /^(https?:\/\/|www\.)[^\s<]*/i

const AddressWithoutLink = Extension.create({
  name: "addressWithoutLink",
  markdownTokenName: "addressWithoutLink",
  markdownTokenizer: {
    name: "addressWithoutLink",
    level: "inline",
    start: (source) => source.search(addressStart),
    tokenize: (source) => {
      const [address, opening] = wholeAddress.exec(source) ?? []
      if (address === undefined || opening === undefined) return undefined
      if (addressAtStart(address) !== null) return undefined
      return { type: "addressWithoutLink", raw: opening, text: opening }
    },
  },
  parseMarkdown: (token, helpers) => helpers.createTextNode(token.text ?? ""),
})

const spacing = () => ({
  spread: {
    default: false,
    parseHTML: (element: HTMLElement) => element.hasAttribute("data-spread"),
    renderHTML: ({ spread }: { spread?: unknown }) =>
      spread === true ? { "data-spread": "" } : {},
  },
})

function isSpread(node: JSONContent): boolean {
  return node.attrs?.spread === true
}

type Render = NonNullable<typeof ListItem.config.renderMarkdown>
type RenderArguments = Parameters<Render>

function renderItems(...[node, helpers]: RenderArguments): string {
  return helpers.renderChildren(
    node.content ?? [],
    isSpread(node) ? "\n\n" : "\n"
  )
}

const itemMarker = /^\S+ /

function renderSpreadItem(
  renderWhole: (...args: RenderArguments) => string,
  ...[node, helpers, context]: RenderArguments
): string {
  const [first, ...rest] = node.content ?? []
  if (!isSpread(node) || first === undefined) {
    return renderWhole(node, helpers, context)
  }
  const opening = renderWhole({ ...node, content: [first] }, helpers, context)
  const indent = " ".repeat(itemMarker.exec(opening)?.[0].length ?? 2)
  const below = rest.map((child, index) =>
    (helpers.renderChild?.(child, index + 1) ?? helpers.renderChildren([child]))
      .split("\n")
      .map((line) => (line === "" ? "" : indent + line))
      .join("\n")
  )
  return [opening, ...below].join("\n\n")
}

const readByMarked = {
  name: "orderedList",
  level: "block" as const,
  start: () => -1,
  tokenize: () => undefined,
}

const shortestFence = 3

function fenceFor(code: string): string {
  const runs = code.match(/`+/g) ?? []
  const longest = Math.max(0, ...runs.map((run) => run.length))
  return "`".repeat(Math.max(shortestFence, longest + 1))
}

function codeOf(node: JSONContent): string {
  return (node.content ?? []).map(({ text }) => text ?? "").join("")
}

export const textExtensions = [
  StarterKit.configure({
    document: false,
    bulletList: false,
    orderedList: false,
    listItem: false,
    code: false,
    codeBlock: false,
    trailingNode: false,
    underline: false,
    link: {
      openOnClick: false,
      autolink: false,
      isAllowedUri: (url) => safeUrl(url) !== "",
    },
  }),
  Code.extend({ excludes: "" }),
  CodeBlock.extend({
    renderMarkdown: (node) => {
      const code = codeOf(node)
      const fence = fenceFor(code)
      return `${fence}${String(node.attrs?.language ?? "")}\n${code}\n${fence}`
    },
  }),
  BulletList.extend({
    addAttributes() {
      return { ...this.parent?.(), ...spacing() }
    },
    renderMarkdown: renderItems,
  }),
  OrderedList.extend({
    markdownTokenizer: readByMarked,
    parseMarkdown: (token, helpers) =>
      token.ordered === true
        ? {
            type: "orderedList",
            attrs: { start: Number(token.start ?? 1) },
            content: helpers.parseChildren(token.items ?? []),
          }
        : [],
    addAttributes() {
      return { ...this.parent?.(), ...spacing() }
    },
    renderMarkdown: renderItems,
  }),
  TaskList.extend({
    addAttributes() {
      return { ...this.parent?.(), ...spacing() }
    },
    renderMarkdown: renderItems,
  }),
  ListItem.extend({
    addAttributes() {
      return { ...this.parent?.(), ...spacing() }
    },
    renderMarkdown(...args) {
      return renderSpreadItem(this.parent ?? (() => ""), ...args)
    },
  }),
  TaskItem.extend({
    addAttributes() {
      return { ...this.parent?.(), ...spacing() }
    },
    renderMarkdown(...args) {
      return renderSpreadItem(this.parent ?? (() => ""), ...args)
    },
  }).configure({ nested: true }),
  TableKit.configure({ table: { resizable: false } }),
  Mention,
  AddressWithoutLink,
]
